package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/lalithaar/cozy-mug/internal/routegen"
)

// runRoutes scans a convention-based routes/ tree and either prints the route
// table (default) or emits generated registration glue (--gen). It is the
// user-facing front of file-route codegen (ADR 0024).
func runRoutes(args []string) error {
	dir := "routes"
	gen := false
	out := ""
	module := ""
	pkg := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-dir", "--dir":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			dir = args[i+1]
			i++
		case "-gen", "--gen":
			gen = true
		case "-out", "--out":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			out = args[i+1]
			i++
		case "-module", "--module":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			module = args[i+1]
			i++
		case "-package", "--package":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			pkg = args[i+1]
			i++
		default:
			dir = args[i]
		}
	}

	routes, err := routegen.Scan(dir)
	if err != nil {
		return err
	}
	if !gen {
		printRoutes(os.Stdout, dir, routes)
		return nil
	}
	return writeRoutes(dir, out, module, pkg, routes)
}

func writeRoutes(dir, out, module, pkg string, routes []routegen.Route) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	modRoot, modPath, err := findModule(absDir)
	if err != nil {
		return err
	}
	if module != "" {
		modPath = module
	}
	relDir, err := filepath.Rel(modRoot, absDir)
	if err != nil {
		return err
	}
	relDir = filepath.ToSlash(relDir)

	if out == "" {
		out = filepath.Join(filepath.Dir(absDir), "gen", "routes_gen.go")
	}

	aggregate, copies, err := routegen.Emit(routes, routegen.Options{
		Module:    modPath,
		RoutesDir: relDir,
		Package:   pkg,
	})
	if err != nil {
		return err
	}
	// Per-directory files first: each holds the adapter closures for its own
	// routes, in the route package.
	for _, c := range copies {
		path := filepath.Join(absDir, filepath.FromSlash(c.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, c.Src, 0o644); err != nil {
			return err
		}
		fmt.Printf("generated %s\n", filepath.ToSlash(path))
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, aggregate, 0o644); err != nil {
		return err
	}
	fmt.Printf("generated %s\n", filepath.ToSlash(out))
	return nil
}

// findModule walks up from dir to the go.mod and returns its directory and the
// declared module path.
func findModule(dir string) (root, module string, err error) {
	for {
		gm := filepath.Join(dir, "go.mod")
		if f, err := os.Open(gm); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if rest, ok := strings.CutPrefix(line, "module "); ok {
					return dir, strings.TrimSpace(rest), nil
				}
			}
			return "", "", fmt.Errorf("%s: no module line", gm)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", fmt.Errorf("no go.mod found above %s", dir)
		}
		dir = parent
	}
}

func printRoutes(w io.Writer, dir string, routes []routegen.Route) {
	if len(routes) == 0 {
		fmt.Fprintf(w, "no routes found under %s\n", dir)
		return
	}

	type row struct{ method, pattern, file string }
	var rows []row
	for _, r := range routes {
		for _, h := range r.Handlers {
			rows = append(rows, row{h.Method, r.Pattern, r.File})
		}
	}

	mw, pw := 0, 0
	for _, r := range rows {
		if len(r.method) > mw {
			mw = len(r.method)
		}
		if len(r.pattern) > pw {
			pw = len(r.pattern)
		}
	}
	for _, r := range rows {
		fmt.Fprintf(w, "%-*s  %-*s  %s\n", mw, r.method, pw, r.pattern, r.file)
	}
}
