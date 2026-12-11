package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/lalithaar/cozy-mug/internal/appgen"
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
	out, err = filepath.Abs(out)
	if err != nil {
		return err
	}

	// The app root holds gen/: the parent of routes/ for a conventional layout,
	// or the grandparent of an explicit --out. The copy and the handle live under
	// it, so an example nested in a bigger module writes its own gen/.
	appRoot := filepath.Dir(filepath.Dir(out))
	genRoot := filepath.Dir(out)
	relApp, err := filepath.Rel(modRoot, appRoot)
	if err != nil {
		return err
	}
	appRel := filepath.ToSlash(relApp)
	if appRel == "." {
		appRel = ""
	}
	routesRel, err := filepath.Rel(appRoot, absDir)
	if err != nil {
		return err
	}
	routesRel = filepath.ToSlash(routesRel)
	if routesRel == ".." || strings.HasPrefix(routesRel, "../") {
		return fmt.Errorf("routes dir %s is outside the app root %s (the copy under gen/app mirrors the app root)", absDir, appRoot)
	}

	handlePath := strings.TrimSuffix(modPath, "/")
	if appRel != "" {
		handlePath += "/" + appRel
	}
	handlePath += "/" + routegen.HandleDir

	copy := appCopy{
		appRoot:   appRoot,
		genRoot:   genRoot,
		module:    modPath,
		appRel:    appRel,
		dirName:   "app",
		routesRel: routesRel,
	}

	// One model scan feeds both artifacts: the data handle the adapters use and
	// (elsewhere) the migration SQL. Write the handle first so a name clash
	// stops the run before any route file changes. The handle names the copy's
	// model packages, so a handler body and the handle agree on the model type.
	models, err := appgen.Scan(appRoot)
	if err != nil {
		return err
	}
	handle, err := appgen.WriteWith(appRoot, models, func(p string) string {
		if np, ok := copy.rewriteImport(p); ok {
			return np
		}
		return p
	})
	if err != nil {
		return err
	}
	fmt.Printf("generated %s\n", filepath.ToSlash(handle))

	aggregate, copies, err := routegen.Emit(routes, routegen.Options{
		Module:         modPath,
		RoutesDir:      relDir,
		Package:        pkg,
		HandlePath:     handlePath,
		CopyImportRoot: copy.genPrefix() + "/" + routesRel,
		RewriteImport: func(p string) string {
			if np, ok := copy.rewriteImport(p); ok {
				return np
			}
			return p
		},
	})
	if err != nil {
		return err
	}
	copy.copies = copies
	for _, r := range routes {
		copy.inputs = append(copy.inputs, path.Join(routesRel, r.File))
	}

	// Rebuild the app copy: every hand-written file, with the app's own imports
	// pointed at the copy and one adapter per route directory. Nothing is written
	// into the source tree.
	written, err := writeAppCopy(copy)
	if err != nil {
		return err
	}
	for _, w := range written {
		fmt.Printf("generated %s\n", filepath.ToSlash(w))
	}

	// The old shape wrote the adapters beside the handlers; remove them so the
	// source tree does not hold generated code.
	for _, c := range copies {
		stale := filepath.Join(absDir, filepath.FromSlash(c.Path))
		if err := os.Remove(stale); err == nil {
			fmt.Printf("removed stale %s\n", filepath.ToSlash(stale))
		}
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
