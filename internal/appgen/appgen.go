// Package appgen scans an app's Go source for models and turns that one scan
// into (a) the per-request data handle in gen/appdb and (b) the reviewable
// migration SQL `cozy migrate new` writes. Source analysis only: generation
// must not need a compiled app, and a route file is not compiled at all.
//
// See docs/specs/20261211-design-db-accessor.md.
package appgen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Column is one parsed model column, kept as syntax so the SQL renderer can map
// it per dialect without reflecting on a compiled type.
type Column struct {
	Name   string
	Expr   ast.Expr
	Auto   bool
	Index  bool
	Unique bool
}

// Model is one struct embedding data.Model with a table name in its db tag.
type Model struct {
	Table      string   // db:"note_tags" -> "note_tags"
	Type       string   // Go type name
	Pkg        string   // package name of the declaration
	ImportPath string   // module-prefixed path; "" for package main
	File       string   // relative to the scan root, for error messages
	Cols       []Column // parsed columns, in declaration order
}

// Scan walks root and returns every model declaration it finds, sorted by table
// name. It is permissive: identity problems (package main, two models with one
// table) are reported by Render, so `cozy migrate new` keeps working for an app
// whose models cannot be imported by the generated handle.
func Scan(root string) ([]Model, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	modRoot, modPath, err := ModulePath(absRoot)
	if err != nil {
		return nil, err
	}

	var models []Model
	err = filepath.WalkDir(absRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			// gen/ holds generated output, including the app copy under gen/app.
			// Scanning it would find the same models twice.
			case "vendor", "node_modules", ".git", "testdata", "gen":
				if path != absRoot {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		found, err := parseFile(path, modRoot, modPath)
		if err != nil {
			return err
		}
		models = append(models, found...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].Table < models[j].Table })
	return models, nil
}

// ModulePath walks up from dir to the go.mod and returns its directory and the
// module path it declares.
func ModulePath(dir string) (root, module string, err error) {
	for {
		gm := filepath.Join(dir, "go.mod")
		if b, rerr := os.ReadFile(gm); rerr == nil {
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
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

func parseFile(path, modRoot, modPath string) ([]Model, error) {
	relFile := relPath(modRoot, path)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		// Degrade rather than abort a whole run: an unparseable file (one being
		// edited, say) is not model input this pass.
		return nil, nil
	}
	if hasBuildTag(f, "cozygen") {
		// A generator-input file is never compiled, so a model in it cannot be
		// imported by the generated handle. Migration SQL still sees it: that is
		// the existing source-vs-compiled gap (design 6.8, section 8).
		return nil, nil
	}

	dir := filepath.Dir(path)
	importPath := ""
	if dir != modRoot {
		sub, err := filepath.Rel(modRoot, dir)
		if err == nil {
			importPath = modPath + "/" + filepath.ToSlash(sub)
		}
	} else {
		importPath = modPath
	}
	if f.Name.Name == "main" {
		importPath = ""
	}

	var models []Model
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			table, isModel := modelTable(st)
			if !isModel || table == "" {
				continue
			}
			if ts.TypeParams != nil && len(ts.TypeParams.List) > 0 {
				return nil, fmt.Errorf("appgen: %s: model %s has type parameters; models must be plain structs", relFile, ts.Name.Name)
			}
			m := Model{
				Table:      table,
				Type:       ts.Name.Name,
				Pkg:        f.Name.Name,
				ImportPath: importPath,
				File:       relFile,
			}
			collectColumns(st, &m.Cols)
			models = append(models, m)
		}
	}
	return models, nil
}

// hasBuildTag reports whether the file's build constraint mentions tag.
func hasBuildTag(f *ast.File, tag string) bool {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			break
		}
		for _, c := range cg.List {
			line := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if rest, ok := strings.CutPrefix(line, "go:build"); ok && strings.Contains(rest, tag) {
				return true
			}
		}
	}
	return false
}

func relPath(root, path string) string {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(r)
}

// modelTable returns the table name declared on the embedded data.Model field.
func modelTable(st *ast.StructType) (string, bool) {
	for _, f := range st.Fields.List {
		if len(f.Names) != 0 || !isModelField(f) {
			continue
		}
		db := tagValue(f, "db")
		if db == "" || db == "-" {
			continue
		}
		parts := strings.Fields(db)
		if len(parts) == 0 || strings.HasPrefix(parts[0], "ref:") {
			continue
		}
		return strings.ToLower(parts[0]), true
	}
	return "", false
}

// tagValue reads one key from a struct field's tag literal.
func tagValue(f *ast.Field, key string) string {
	if f.Tag == nil {
		return ""
	}
	s, err := strconv.Unquote(f.Tag.Value)
	if err != nil {
		return ""
	}
	return reflect.StructTag(s).Get(key)
}

func isModelField(f *ast.Field) bool {
	if len(f.Names) != 0 {
		return false
	}
	if sel, ok := f.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Model" {
		return true
	}
	if id, ok := f.Type.(*ast.Ident); ok && id.Name == "Model" {
		return true
	}
	return false
}

func collectColumns(st *ast.StructType, cols *[]Column) {
	for _, f := range st.Fields.List {
		if len(f.Names) == 0 && isModelField(f) {
			continue
		}

		db := tagValue(f, "db")
		if db == "" && len(f.Names) == 0 {
			if st2, ok := structType(f.Type); ok {
				collectColumns(st2, cols)
				continue
			}
		}
		if db == "" || db == "-" {
			continue
		}
		parts := strings.Fields(db)
		if len(parts) == 0 || strings.HasPrefix(parts[0], "ref:") {
			continue
		}

		flags := map[string]bool{}
		for _, p := range parts[1:] {
			flags[p] = true
		}
		c := Column{
			Name:   strings.ToLower(parts[0]),
			Expr:   f.Type,
			Auto:   flags["auto"],
			Index:  flags["index"],
			Unique: flags["unique"],
		}
		if len(f.Names) == 0 {
			*cols = append(*cols, c)
			continue
		}
		for range f.Names {
			*cols = append(*cols, c)
		}
	}
}

func structType(expr ast.Expr) (*ast.StructType, bool) {
	switch e := expr.(type) {
	case *ast.StructType:
		return e, true
	case *ast.StarExpr:
		if s, ok := e.X.(*ast.StructType); ok {
			return s, true
		}
	}
	return nil, false
}
