package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/lalithaar/cozy-mug/internal/routegen"
)

// digestFile is the manifest of the source files the copy was made from. It is
// written last, so a run that stops midway leaves no manifest and the copy
// reads as stale. `cozy dev` compares it with the source tree before it builds,
// so a copy left behind by an older generation fails loudly instead of quietly
// serving the old handlers.
const digestFile = "cozygen.digest"

// appCopy describes the buildable copy of an app written under gen/app.
//
// The source tree is generator input only: handler bodies, view types, models,
// templates and main are copied, the generator-input route files are replaced by
// one adapter per route directory, and every import of the app's own packages is
// pointed at the copy. `go build ./gen/app` then needs nothing from the source
// tree, which is what makes gen/ a dist-like output.
type appCopy struct {
	appRoot   string   // absolute app root (the directory that holds gen/)
	genRoot   string   // absolute gen/ directory
	module    string   // module path from go.mod
	appRel    string   // app root relative to the module root, slash-separated; "" at the root
	dirName   string   // name of the copy inside gen/, always "app"
	routesRel string   // routes directory relative to appRoot, slash-separated
	inputs    []string // generator-input route files, app-relative; not copied
	copies    []routegen.Copy
}

// sourcePrefix is the import prefix of the app's own packages.
func (c appCopy) sourcePrefix() string {
	if c.appRel == "" {
		return c.module
	}
	return c.module + "/" + c.appRel
}

// genPrefix is the import prefix of the copied packages.
func (c appCopy) genPrefix() string {
	return c.sourcePrefix() + "/gen/" + c.dirName
}

// rewriteImport maps an import path of an app package to its path in the copy.
// Paths outside the app, and anything already under gen/, are left alone.
func (c appCopy) rewriteImport(p string) (string, bool) {
	if p == c.sourcePrefix() {
		return c.genPrefix(), true
	}
	prefix := c.sourcePrefix() + "/"
	if !strings.HasPrefix(p, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(p, prefix)
	if rest == "gen" || strings.HasPrefix(rest, "gen/") {
		return "", false
	}
	return c.genPrefix() + "/" + rest, true
}

// writeAppCopy rebuilds gen/app as a complete copy of the app and returns the
// files it wrote. Old output is deleted first, so a removed route cannot leave a
// stale package behind. The source tree is never written.
func writeAppCopy(c appCopy) ([]string, error) {
	dest := filepath.Join(c.genRoot, c.dirName)
	if err := os.RemoveAll(dest); err != nil {
		return nil, err
	}

	// A generator-input route file is not copied: its directory's adapter holds
	// its body, and copying it would declare the same handler twice.
	replaced := map[string]bool{}
	for _, in := range c.inputs {
		replaced[in] = true
	}
	for _, cp := range c.copies {
		replaced[path.Join(c.routesRel, cp.Path)] = true
	}

	var written []string
	err := filepath.WalkDir(c.appRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(c.appRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && skipSourceDir(rel, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !copySourceFile(name) {
			return nil
		}
		if replaced[rel] {
			return nil
		}

		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".go") {
			src, err = rewriteImportPaths(p, src, c)
			if err != nil {
				return err
			}
			src = stripCozygenTag(src)
			src = stripGenerateDirective(src)
		}
		out := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, src, 0o644); err != nil {
			return err
		}
		written = append(written, out)
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, cp := range c.copies {
		out := filepath.Join(dest, filepath.FromSlash(path.Join(c.routesRel, cp.Path)))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(out, cp.Src, 0o644); err != nil {
			return nil, err
		}
		written = append(written, out)
	}

	// Record what the copy was made from, then write the manifest last so an
	// interrupted run cannot leave a copy that claims to be fresh.
	sums, err := sourceManifest(c.appRoot)
	if err != nil {
		return nil, err
	}
	manifest := filepath.Join(dest, digestFile)
	if err := os.WriteFile(manifest, renderManifest(sums), 0o644); err != nil {
		return nil, err
	}
	return append(written, manifest), nil
}

// skipSourceDir reports whether the copy leaves a directory out. gen/ holds the
// output; migrations, testdata and vendor are not part of the compiled app.
func skipSourceDir(rel, name string) bool {
	switch {
	case rel == "gen", name == "testdata", name == "vendor", name == "node_modules", name == "migrations":
		return true
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// copySourceFile reports whether a file belongs to the app the copy is made
// from. The copy is the compiled app, so it carries no test files and no editor
// files. zz_gen.go is the generator's own adapter name: it is output, not input,
// so it is neither copied nor fingerprinted (an old one in the source tree is
// deleted by the generation run).
func copySourceFile(name string) bool {
	return !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, "_test.go") && name != "zz_gen.go"
}

// sourceManifest hashes every file the copy is made from, keyed by its path
// relative to the app root. Route inputs are included: their bytes become the
// generated adapters, so an edit to one makes the copy stale.
func sourceManifest(appRoot string) (map[string]string, error) {
	sums := map[string]string{}
	err := filepath.WalkDir(appRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(appRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && skipSourceDir(rel, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !copySourceFile(d.Name()) {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sums[rel] = digest(src)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sums, nil
}

func digest(src []byte) string {
	sum := sha256.Sum256(src)
	return hex.EncodeToString(sum[:])
}

// renderManifest writes the manifest in a stable order, so a rerun with no
// source change writes the same bytes.
func renderManifest(sums map[string]string) []byte {
	paths := make([]string, 0, len(sums))
	for p := range sums {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b strings.Builder
	b.WriteString("# Code generated by cozy; DO NOT EDIT.\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "%s  %s\n", sums[p], p)
	}
	return []byte(b.String())
}

func readManifest(path string) (map[string]string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sums := map[string]string{}
	for _, line := range strings.Split(string(src), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		sum, rel, ok := strings.Cut(line, "  ")
		if !ok {
			return nil, fmt.Errorf("appcopy: %s: malformed manifest line %q", path, line)
		}
		sums[rel] = sum
	}
	return sums, nil
}

// checkFresh reports whether gen/app still matches the app source. A copy
// generated before a source change is stale: building it would compile and run
// the old handlers with no warning, so the caller stops and names the files and
// the fix. A project with no gen/app is not on file routes and is not checked.
func checkFresh(appRoot string) error {
	copyDir := filepath.Join(appRoot, "gen", "app")
	if _, err := os.Stat(copyDir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	want, err := readManifest(filepath.Join(copyDir, digestFile))
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("gen/app is stale: it has no %s, so generation did not finish; regenerate before building", digestFile)
		}
		return err
	}
	have, err := sourceManifest(appRoot)
	if err != nil {
		return err
	}
	changed := changedFiles(want, have)
	if len(changed) == 0 {
		return nil
	}
	return fmt.Errorf("gen/app is stale: %d app source file(s) changed since generation (first: %s); regenerate before building", len(changed), changed[0])
}

// changedFiles lists the files whose content differs between two manifests,
// including files added or removed since generation, in sorted order.
func changedFiles(want, have map[string]string) []string {
	var changed []string
	for p, sum := range want {
		if have[p] != sum {
			changed = append(changed, p)
		}
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed
}

// rewriteImportPaths points the imports of one source file at the copy. Only the
// import strings change; every other byte stays, so build directives, doc
// comments and //go:embed lines survive.
func rewriteImportPaths(filename string, src []byte, c appCopy) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.ImportsOnly)
	if err != nil {
		return nil, fmt.Errorf("appcopy: parse %s: %w", filename, err)
	}
	file := fset.File(f.Pos())
	if file == nil {
		return src, nil
	}

	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		np, ok := c.rewriteImport(p)
		if !ok {
			continue
		}
		edits = append(edits, edit{
			start: file.Offset(spec.Path.Pos()),
			end:   file.Offset(spec.Path.End()),
			text:  strconv.Quote(np),
		})
	}
	if len(edits) == 0 {
		return src, nil
	}

	var out []byte
	prev := 0
	for _, e := range edits {
		out = append(out, src[prev:e.start]...)
		out = append(out, e.text...)
		prev = e.end
	}
	out = append(out, src[prev:]...)
	return out, nil
}

// stripCozygenTag drops a `cozygen` build constraint from a copied file. The
// copy is the compiled version of the app, so nothing in it may be excluded from
// the build. Route files never reach here: their directory adapter replaces them.
// stripGenerateDirective drops //go:generate lines from a copied file. The copy
// is compiled output, not generator input: a directive left in it would run
// again from inside gen/app and generate a second, nested copy under gen/app/gen.
func stripGenerateDirective(src []byte) []byte {
	text := string(src)
	if !strings.Contains(text, "//go:generate") {
		return src
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "//go:generate") {
			continue
		}
		kept = append(kept, line)
	}
	return []byte(strings.Join(kept, "\n"))
}

func stripCozygenTag(src []byte) []byte {
	text := string(src)
	header := text
	if i := strings.Index(text, "\npackage "); i >= 0 {
		header = text[:i]
	}
	if !strings.Contains(header, "cozygen") {
		return src
	}
	lines := strings.Split(text, "\n")
	var kept []string
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if i < strings.Count(header, "\n")+1 &&
			((strings.HasPrefix(trimmed, "//go:build") || strings.HasPrefix(trimmed, "// +build")) && strings.Contains(trimmed, "cozygen")) {
			changed = true
			continue
		}
		kept = append(kept, line)
	}
	if !changed {
		return src
	}
	out := strings.Join(kept, "\n")
	out = strings.TrimLeft(out, "\n")
	return []byte(out)
}
