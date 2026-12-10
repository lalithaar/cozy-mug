// Package routegen scans a convention-based routes/ tree and turns it into a
// route table (ADR 0024). It is the front half of the file-route codegen: pure
// source analysis with go/parser/go/ast, no runtime reflection.
//
// Convention (ADR 0024):
//
//	routes/index.go        -> /            (package routes)
//	routes/notes/index.go   -> /notes       (package notes)
//	routes/notes/[id].go    -> /notes/{id}  (package notes)
//
// A bracketed path segment ([id]) is a path parameter. Files export verb-named
// functions (Get/Post/Put/Patch/Delete); a route file may declare several. The
// first N params named like path params receive the URL values; remaining params
// are inputs (e.g. a bound form). Route files are generator input: they may be
// excluded from normal builds with the `cozygen` build tag.
package routegen

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Param is one handler argument: either a typed path param (Name matches a
// {name} in the pattern) or an input such as a bound form.
type Param struct {
	Name string // "" when the Go parameter is unnamed
	Type string // rendered Go type expression, e.g. "int64", "NoteForm"
}

// Handler is one exported verb function found in a route file.
type Handler struct {
	Func       string   // "Get", "Post", ...
	Method     string   // "GET", "POST", ...
	Params     []Param  // typed params, in declaration order
	Return     []string // rendered return types (0, 1, or 2 entries)
	View       string   // template override from a `//cozy:view <name>` doc comment
	ResultText string   // rendered result list, e.g. "(NoteView)"; "" when none
	BodyText   string   // the body as written, comments included, braces included
}

// Import is one import declared by a route file. The generated file reuses it
// under the same name, so type expressions in a copied body keep resolving.
type Import struct {
	Name string // explicit alias; "" when the file has none
	Path string // unquoted import path
}

// Route is one file's contribution to the route table.
type Route struct {
	Pattern    string  // "/", "/notes", "/notes/{id}"
	File       string  // path relative to the scan root, slash-separated
	Package    string  // Go package declared by the file
	PathParams []Param // params from the pattern, in order (types unknown here)
	Handlers   []Handler
	Imports    []Import // imports of the route file, in declaration order
}

var verbs = map[string]string{
	"Get":    "GET",
	"Post":   "POST",
	"Put":    "PUT",
	"Patch":  "PATCH",
	"Delete": "DELETE",
}

var methodRank = map[string]int{"GET": 0, "POST": 1, "PUT": 2, "PATCH": 3, "DELETE": 4}

// Scan walks root and returns its route table, sorted by pattern then method.
func Scan(root string) ([]Route, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("routegen: %s is not a directory", root)
	}

	var routes []Route
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") || name == genFileName {
			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		relDir := path.Dir(rel)
		if relDir == "." {
			relDir = ""
		}

		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("routegen: parse %s: %w", rel, err)
		}
		handlers, err := handlersIn(fset, f)
		if err != nil {
			return fmt.Errorf("routegen: %s: %w", rel, err)
		}
		if len(handlers) == 0 {
			// A plain compiled file in the route directory (view and form types,
			// helpers). It is not generator input, so it carries no tag and its
			// name does not have to be index.go or [param].go.
			return nil
		}
		if !hasCozygenTag(f) {
			return fmt.Errorf("routegen: %s: route files are generator input; add the //go:build cozygen tag", rel)
		}
		pkg := f.Name.Name
		if want := packageForDir(relDir); want != "" && pkg != want {
			return fmt.Errorf("routegen: %s: expected package %q for directory %q, got %q (one package per directory)", rel, want, relDir, pkg)
		}

		pattern, pathParams, err := patternFor(relDir, name)
		if err != nil {
			return fmt.Errorf("routegen: %s: %w", rel, err)
		}
		for _, pp := range pathParams {
			if pp.Name == scopeName {
				return fmt.Errorf("routegen: %s: path parameter %q is reserved for the request scope", rel, pp.Name)
			}
		}
		for _, h := range handlers {
			if err := checkParams(rel, h, pathParams); err != nil {
				return err
			}
		}
		routes = append(routes, Route{
			Pattern:    pattern,
			File:       rel,
			Package:    pkg,
			PathParams: pathParams,
			Handlers:   handlers,
			Imports:    importsOf(f),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Pattern != routes[j].Pattern {
			return routes[i].Pattern < routes[j].Pattern
		}
		return routes[i].File < routes[j].File
	})
	return routes, nil
}

// packageForDir returns the expected package name for a route directory: the
// root is "routes"; a subdirectory is named after its base segment.
func packageForDir(relDir string) string {
	if relDir == "" {
		return "routes"
	}
	base := path.Base(relDir)
	base = strings.Trim(base, "[]")
	var b strings.Builder
	for _, r := range base {
		if r == '-' || r == '.' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// patternFor maps a route file to a URL pattern plus its path params.
//
// index.go is the collection at its directory. Any other file is a member: its
// name is the path param, so notes/id.go serves /notes/{id}. Directory segments
// are always literal, because a bracketed name cannot appear in an import path.
func patternFor(relDir, fileName string) (string, []Param, error) {
	var segs []string
	var params []Param
	if relDir != "" {
		for _, s := range strings.Split(relDir, "/") {
			if _, ok := bracketed(s); ok {
				return "", nil, fmt.Errorf("directory %q: a bracketed name cannot be an import path; name it %q and put the param in a member file", s, strings.Trim(s, "[]"))
			}
			segs = append(segs, s)
		}
	}

	if fileName != "index.go" {
		name := strings.TrimSuffix(fileName, ".go")
		if !isIdent(name) {
			return "", nil, fmt.Errorf("invalid route file %q (use index.go, or a file named after its path param)", fileName)
		}
		segs = append(segs, "{"+name+"}")
		params = append(params, Param{Name: name})
	}

	if len(segs) == 0 {
		return "/", params, nil
	}
	return "/" + strings.Join(segs, "/"), params, nil
}

// isScopeType reports whether a type expression names the framework scope.
func isScopeType(typ string) bool {
	t := strings.TrimPrefix(typ, "*")
	return t == "Scope" || strings.HasSuffix(t, ".Scope")
}

func bracketed(s string) (string, bool) {
	if len(s) >= 3 && strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		name := s[1 : len(s)-1]
		if isIdent(name) {
			return name, true
		}
	}
	return "", false
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// genFileName is the file the generator writes into a route directory; the
// scanner never reads its own output back as route input.
const genFileName = "zz_gen.go"

// scopeName is the name a handler uses for the request scope. The generator
// declares it; a route file must not declare it.
const scopeName = "db"

// hasCozygenTag reports whether the file's build constraint is `cozygen`.
func hasCozygenTag(f *ast.File) bool {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			break
		}
		for _, c := range cg.List {
			line := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
			if rest, ok := strings.CutPrefix(line, "go:build"); ok && strings.Contains(rest, "cozygen") {
				return true
			}
		}
	}
	return false
}

func importsOf(f *ast.File) []Import {
	var out []Import
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		imp := Import{Path: p}
		if spec.Name != nil {
			imp.Name = spec.Name.Name
		}
		out = append(out, imp)
	}
	return out
}

// handlersIn collects exported verb funcs from a parsed file.
func handlersIn(fset *token.FileSet, f *ast.File) ([]Handler, error) {
	seen := map[string]bool{}
	var out []Handler
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name == nil {
			continue
		}
		method, ok := verbs[fn.Name.Name]
		if !ok {
			continue
		}
		if seen[method] {
			return nil, fmt.Errorf("duplicate %s handler (declare each verb once per file)", fn.Name.Name)
		}
		seen[method] = true
		if declaresName(fn.Body, scopeName) {
			return nil, fmt.Errorf("%s: body declares %s; that name is reserved for the request scope", fn.Name.Name, scopeName)
		}
		out = append(out, Handler{
			Func:       fn.Name.Name,
			Method:     method,
			Params:     paramsOf(fn.Type.Params),
			Return:     resultsOf(fn.Type.Results),
			View:       viewDirective(fn.Doc),
			ResultText: resultText(fset, fn),
			BodyText:   bodyText(fset, f, fn),
		})
	}
	sort.Slice(out, func(i, j int) bool { return methodRank[out[i].Method] < methodRank[out[j].Method] })
	return out, nil
}

func paramsOf(fl *ast.FieldList) []Param {
	if fl == nil {
		return nil
	}
	var out []Param
	for _, field := range fl.List {
		typ := exprString(field.Type)
		if len(field.Names) == 0 {
			out = append(out, Param{Type: typ})
			continue
		}
		for _, n := range field.Names {
			out = append(out, Param{Name: n.Name, Type: typ})
		}
	}
	return out
}

func resultsOf(fl *ast.FieldList) []string {
	if fl == nil {
		return nil
	}
	var out []string
	for _, field := range fl.List {
		typ := exprString(field.Type)
		if len(field.Names) == 0 {
			out = append(out, typ)
			continue
		}
		for range field.Names {
			out = append(out, typ)
		}
	}
	return out
}

// resultText renders a handler's result list as it follows `func()`, e.g.
// " NoteView" or " (NoteView, error)"; "" when the handler returns nothing.
// go/printer does not print a bare *ast.FieldList, so it is wrapped in a
// FuncType and the empty parameter list is trimmed off again.
func resultText(fset *token.FileSet, fn *ast.FuncDecl) string {
	if fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
		return ""
	}
	var b strings.Builder
	if err := printer.Fprint(&b, fset, &ast.FuncType{Results: fn.Type.Results}); err != nil {
		return ""
	}
	return strings.TrimPrefix(b.String(), "func()")
}

// bodyText renders a handler body exactly as written, comments included. The
// generated adapter re-emits it, so `return` and every local keep their meaning.
func bodyText(fset *token.FileSet, f *ast.File, fn *ast.FuncDecl) string {
	if fn.Body == nil {
		return "{}"
	}
	var comments []*ast.CommentGroup
	for _, cg := range f.Comments {
		if cg.Pos() >= fn.Body.Pos() && cg.End() <= fn.Body.End() {
			comments = append(comments, cg)
		}
	}
	var b strings.Builder
	cfg := printer.Config{Mode: printer.UseSpaces | printer.TabIndent, Tabwidth: 8}
	if err := cfg.Fprint(&b, fset, &printer.CommentedNode{Node: fn.Body, Comments: comments}); err != nil {
		return "{}"
	}
	return b.String()
}

// declaresName reports whether a body declares a local with the given name at
// any block level, ignoring nested function literals (their locals are theirs).
func declaresName(body *ast.BlockStmt, name string) bool {
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			if v.Tok == token.DEFINE {
				for _, lhs := range v.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == name {
						found = true
					}
				}
			}
		case *ast.DeclStmt:
			gd, ok := v.Decl.(*ast.GenDecl)
			if !ok {
				return true
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, id := range vs.Names {
					if id.Name == name {
						found = true
					}
				}
			}
		}
		return true
	})
	return found
}

func exprString(e ast.Expr) string {
	var b strings.Builder
	if err := printer.Fprint(&b, token.NewFileSet(), e); err != nil {
		return "?"
	}
	return b.String()
}

// viewDirective reads an optional `//cozy:view <name>` from a handler's doc
// comment, overriding the convention-mapped template name.
func viewDirective(doc *ast.CommentGroup) string {
	if doc == nil {
		return ""
	}
	for _, c := range doc.List {
		text := strings.TrimSpace(strings.TrimPrefix(c.Text, "//"))
		if rest, ok := strings.CutPrefix(text, "cozy:view"); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// checkParams verifies a handler declares every path param with a supported
// type, and that it does not declare the request scope. Non-path params are
// inputs (forms) and are left unconstrained here.
func checkParams(file string, h Handler, pathParams []Param) error {
	types := map[string]string{}
	for _, p := range h.Params {
		if p.Name == scopeName || isScopeType(p.Type) {
			return fmt.Errorf("routegen: %s: %s: do not declare the scope; the generator adds %s", file, h.Func, scopeName)
		}
		if p.Name != "" {
			types[p.Name] = p.Type
		}
	}
	for _, pp := range pathParams {
		typ, ok := types[pp.Name]
		if !ok {
			return fmt.Errorf("routegen: %s: %s missing path parameter %q", file, h.Func, pp.Name)
		}
		switch typ {
		case "string", "int", "int64":
		default:
			return fmt.Errorf("routegen: %s: %s path parameter %q has unsupported type %q (want string, int, or int64)", file, h.Func, pp.Name, typ)
		}
	}
	return nil
}
