package routegen

import (
	"fmt"
	"go/format"
	"path"
	"sort"
	"strings"
)

// Import paths the generated glue needs.
// HandleDir is where the per-request data handle lives, relative to the module
// root. Emit imports it as Options.HandlePath.
const HandleDir = "gen/appdb"

// HandlePkg is the package name of the generated handle.
const HandlePkg = "appdb"

const (
	corePath    = "github.com/lalithaar/cozy-mug/core"
	dataPath    = "github.com/lalithaar/cozy-mug/data"
	formPath    = "github.com/lalithaar/cozy-mug/form"
	routerPath  = "github.com/lalithaar/cozy-mug/router"
	httpPath    = "net/http"
	strconvPath = "strconv"
)

// Options configures code emission for a scanned routes tree.
type Options struct {
	Module     string // import path prefix (from go.mod), e.g. "example.com/app"
	RoutesDir  string // scanned directory relative to the module root, e.g. "routes"
	Package    string // generated package name; defaults to "cozygen"
	HandlePath string // import path of the generated data handle; defaults to Module + "/gen/appdb"
	// CopyImportRoot is the import path the per-directory adapters have when they
	// are written into the app copy under gen/app (for example
	// "example.com/app/gen/app/routes"). Empty keeps the aggregate importing the
	// source tree, which is the shape a hand-wired app needs.
	CopyImportRoot string
	// RewriteImport maps an import path the adapter would use to the one it must
	// use in the copy (the route file's own imports of app packages). nil keeps
	// every path as written.
	RewriteImport func(string) string
}

// Copy is one generated file written into the routes tree, next to the route
// files it adapts. Its package is the route package, so the handler's own types
// keep resolving.
type Copy struct {
	Path string // relative to the routes root, slash-separated, e.g. "notes/zz_gen.go"
	Src  []byte
}

// Emit renders the generated glue for a scanned route tree (ADR 0024).
//
// It returns the aggregate registration file (package Options.Package, default
// "cozygen") and one file per route directory. The per-directory file declares
// only Register: each handler body is re-emitted inside its adapter closure,
// where `db` is bound to the request scope, so the author writes no injected
// parameter and the body appears once.
//
// Handler contract:
//   - Params: typed path params (string/int/int64) matching the pattern by name,
//     then at most one named input, bound via form.Bind (the body receives its
//     .Value; an invalid form re-renders as 422 on a view).
//   - Returns: a view struct (rendered, 200/422), (view, error), core.Response,
//     or (core.Response, error). Errors go through c.Error.
//   - Names the generator declares: `db` (the request data handle, always) and,
//     when the handler has a form input, `bound` (the *form.Form[T]: Valid(),
//     Raw, Errors). A body that needs to re-render with field errors returns a
//     view holding `bound`; the adapter renders 422 when it is invalid.
//   - Templates: index.go GET/POST -> "<dir>/index", [id].go GET/POST ->
//     "<dir>/show", PUT/PATCH -> "<dir>/edit"; override with `//cozy:view <name>`.
func Emit(routes []Route, opts Options) (aggregate []byte, copies []Copy, err error) {
	if opts.HandlePath == "" {
		opts.HandlePath = strings.TrimSuffix(opts.Module, "/") + "/" + HandleDir
	}
	dirs := routeDirs(routes)
	copies = make([]Copy, 0, len(dirs))
	for _, dir := range dirs {
		src, err := emitDir(routes, dir, opts)
		if err != nil {
			return nil, nil, err
		}
		copies = append(copies, Copy{Path: path.Join(dir, genFileName), Src: src})
	}
	aggregate, err = emitAggregate(routes, dirs, opts)
	if err != nil {
		return nil, nil, err
	}
	return aggregate, copies, nil
}

// routeDirs returns the distinct route directories of the scan, sorted by the
// import path they produce.
func routeDirs(routes []Route) []string {
	seen := map[string]bool{}
	var dirs []string
	for _, r := range routes {
		dir := routeRelDir(r.File)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs
}

type usage struct {
	http, strconv, form bool
}

func (u *usage) merge(o usage) {
	u.http = u.http || o.http
	u.strconv = u.strconv || o.strconv
	u.form = u.form || o.form
}

// quals are the local names the generated code uses for the packages it needs.
// They follow the route file's own aliases, so a body that writes coz.Redirect
// keeps working when it is re-emitted.
type quals struct {
	core, data, form, router, http, strconv, handle string
}

func emitDir(routes []Route, dir string, opts Options) ([]byte, error) {
	var inDir []Route
	for _, r := range routes {
		if routeRelDir(r.File) == dir {
			inDir = append(inDir, r)
		}
	}
	if len(inDir) == 0 {
		return nil, fmt.Errorf("routegen: no routes in %q", dir)
	}

	imports, err := collectImports(inDir)
	if err != nil {
		return nil, err
	}
	q := quals{
		core:    imports.local(corePath, "core"),
		data:    imports.local(dataPath, "data"),
		form:    imports.local(formPath, "form"),
		router:  imports.local(routerPath, "router"),
		http:    imports.local(httpPath, "http"),
		strconv: imports.local(strconvPath, "strconv"),
		handle:  imports.local(opts.HandlePath, HandlePkg),
	}

	var body strings.Builder
	var u usage
	for _, r := range inDir {
		for _, h := range r.Handlers {
			code, hu, err := emitHandler(r, h, q)
			if err != nil {
				return nil, err
			}
			u.merge(hu)
			body.WriteString(code)
		}
	}

	// The framework imports the emitted code always needs, and the optional ones.
	need := []struct {
		path string
		used bool
	}{
		{corePath, true},
		{dataPath, true},
		{routerPath, true},
		{opts.HandlePath, true},
		{httpPath, u.http},
		{strconvPath, u.strconv},
		{formPath, u.form},
	}
	force := map[string]bool{}
	for _, n := range need {
		if !n.used {
			continue
		}
		if imports.has(n.path) {
			force[n.path] = true
			continue
		}
		imports.add(Import{Path: n.path})
		force[n.path] = true
	}

	code := body.String()
	lines := imports.selectFor(code, force)
	if opts.RewriteImport != nil {
		lines = rewriteLines(lines, opts.RewriteImport)
	}

	var b strings.Builder
	b.WriteString("// Code generated by cozy; DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", inDir[0].Package)
	writeImports(&b, lines)
	b.WriteString("// Register installs the routes declared in this directory.\n")
	fmt.Fprintf(&b, "func Register(r *%s.Router, appDB *%s.DB) {\n", q.router, q.data)
	b.WriteString(code)
	b.WriteString("}\n")
	return formatSource(b.String())
}

func emitHandler(r Route, h Handler, q quals) (string, usage, error) {
	var u usage

	response, err := classifyReturns(h)
	if err != nil {
		return "", u, fmt.Errorf("routegen: %s %s: %w", r.File, h.Func, err)
	}

	pathNames := map[string]bool{}
	for _, p := range r.PathParams {
		pathNames[p.Name] = true
	}

	var inputs []Param
	for _, p := range h.Params {
		if !pathNames[p.Name] {
			inputs = append(inputs, p)
		}
	}
	if len(inputs) > 1 {
		return "", u, fmt.Errorf("routegen: %s %s: at most one input param is supported, got %d", r.File, h.Func, len(inputs))
	}
	if len(inputs) == 1 && inputs[0].Name == "" {
		return "", u, fmt.Errorf("routegen: %s %s: input param must be named (the generated adapter binds it by name)", r.File, h.Func)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "\t// %s %s\n", h.Method, r.Pattern)
	fmt.Fprintf(&b, "\tr.%s(%q, func(c *%s.Context) %s.Response {\n", methodFunc(h.Method), r.Pattern, q.core, q.core)

	// Path params keep the author's names: the body refers to them directly.
	for _, p := range h.Params {
		if !pathNames[p.Name] {
			continue
		}
		name := p.Name
		switch p.Type {
		case "string":
			fmt.Fprintf(&b, "\t\t%s := c.Param(%q)\n", name, name)
		case "int":
			u.strconv = true
			fmt.Fprintf(&b, "\t\t%s, err := %s.Atoi(c.Param(%q))\n", name, q.strconv, name)
			fmt.Fprintf(&b, "\t\tif err != nil {\n\t\t\treturn c.Error(%s.NotFound(err))\n\t\t}\n", q.core)
		case "int64":
			u.strconv = true
			fmt.Fprintf(&b, "\t\t%s, err := %s.ParseInt(c.Param(%q), 10, 64)\n", name, q.strconv, name)
			fmt.Fprintf(&b, "\t\tif err != nil {\n\t\t\treturn c.Error(%s.NotFound(err))\n\t\t}\n", q.core)
		default:
			return "", u, fmt.Errorf("routegen: %s %s: path param %q has unsupported type %q", r.File, h.Func, name, p.Type)
		}
	}

	// The request handle. The body uses it under the reserved name db, and
	// `_ = db` keeps the closure legal when the route reads no data.
	fmt.Fprintf(&b, "\t\t%s := %s.With(appDB, c.R.Context())\n", scopeName, q.handle)
	fmt.Fprintf(&b, "\t\t_ = %s\n", scopeName)

	bind := "bound"
	if len(inputs) == 1 {
		u.form = true
		if inputs[0].Name == bind {
			return "", u, fmt.Errorf("routegen: %s %s: input param %q is reserved for the bound form", r.File, h.Func, inputs[0].Name)
		}
		fmt.Fprintf(&b, "\t\t%s := %s.Bind[%s](c)\n", bind, q.form, inputs[0].Type)
		fmt.Fprintf(&b, "\t\t%s := %s.Value\n", inputs[0].Name, bind)
	}

	// The body becomes a function literal of the declared result list, so its
	// return statements keep their meaning without being rewritten.
	call := "func()" + h.ResultText + " " + h.BodyText + "()"

	if response {
		if len(h.Return) == 2 {
			fmt.Fprintf(&b, "\t\tv, err := %s\n", call)
			b.WriteString("\t\tif err != nil {\n\t\t\treturn c.Error(err)\n\t\t}\n")
			b.WriteString("\t\treturn v\n")
		} else {
			fmt.Fprintf(&b, "\t\treturn %s\n", call)
		}
		b.WriteString("\t})\n")
		return b.String(), u, nil
	}

	tmpl, err := templateName(r, h, routeRelDir(r.File))
	if err != nil {
		return "", u, err
	}
	ptr := strings.HasPrefix(h.Return[0], "*")
	renderArg := "&v"
	if ptr {
		renderArg = "v"
	}

	if len(h.Return) == 2 {
		fmt.Fprintf(&b, "\t\tv, err := %s\n", call)
		b.WriteString("\t\tif err != nil {\n\t\t\treturn c.Error(err)\n\t\t}\n")
	} else {
		fmt.Fprintf(&b, "\t\tv := %s\n", call)
	}

	u.http = true
	if len(inputs) == 1 {
		fmt.Fprintf(&b, "\t\tstatus := %s.StatusOK\n", q.http)
		fmt.Fprintf(&b, "\t\tif !%s.Valid() {\n\t\t\tstatus = %s.StatusUnprocessableEntity\n\t\t}\n", bind, q.http)
		fmt.Fprintf(&b, "\t\treturn c.Render(status, %q, %s)\n", tmpl, renderArg)
	} else {
		fmt.Fprintf(&b, "\t\treturn c.Render(%s.StatusOK, %q, %s)\n", q.http, tmpl, renderArg)
	}
	b.WriteString("\t})\n")
	return b.String(), u, nil
}

func emitAggregate(routes []Route, dirs []string, opts Options) ([]byte, error) {
	pkg := opts.Package
	if pkg == "" {
		pkg = "cozygen"
	}
	module := strings.TrimSuffix(opts.Module, "/")
	routesDir := strings.Trim(opts.RoutesDir, "/")

	var b strings.Builder
	b.WriteString("// Code generated by cozy; DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)

	root := importPath(module, routesDir, "")
	if opts.CopyImportRoot != "" {
		root = strings.TrimSuffix(opts.CopyImportRoot, "/")
	}

	lines := []importLine{{path: dataPath}, {path: routerPath}}
	for i, dir := range dirs {
		p := root
		if dir != "" {
			p += "/" + dir
		}
		lines = append(lines, importLine{name: fmt.Sprintf("r%d", i), path: p})
	}
	writeImports(&b, lines)

	b.WriteString("// Register installs every file route onto r.\n")
	fmt.Fprintf(&b, "func Register(r *router.Router, appDB *data.DB) {\n")
	fmt.Fprintf(&b, "\tif appDB == nil {\n\t\tpanic(%q)\n\t}\n", "cozygen: Register(r, nil): "+firstRoute(routes)+" needs a database handle")
	for i := range dirs {
		fmt.Fprintf(&b, "\tr%d.Register(r, appDB)\n", i)
	}
	b.WriteString("}\n")
	return formatSource(b.String())
}

// firstRoute names the first bound route, so the boot panic points at something.
func firstRoute(routes []Route) string {
	for _, r := range routes {
		for _, h := range r.Handlers {
			return h.Method + " " + r.Pattern
		}
	}
	return "no route"
}

// importSet holds the imports of every route file in one directory, deduped by
// path, with the local names the generated file will use.
type importSet struct {
	byPath map[string]string
	order  []string
}

func collectImports(routes []Route) (*importSet, error) {
	s := &importSet{byPath: map[string]string{}}
	byName := map[string]string{}
	for _, r := range routes {
		for _, imp := range r.Imports {
			name := imp.Name
			if name == "" {
				name = path.Base(imp.Path)
			}
			if prev, ok := s.byPath[imp.Path]; ok {
				if prev != name {
					return nil, fmt.Errorf("routegen: %s: package %q is imported as both %q and %q in one directory", r.File, imp.Path, prev, name)
				}
				continue
			}
			if other, ok := byName[name]; ok && other != imp.Path && name != "_" && name != "." {
				return nil, fmt.Errorf("routegen: %s: name %q is imported from both %q and %q", r.File, name, other, imp.Path)
			}
			s.byPath[imp.Path] = name
			byName[name] = imp.Path
			s.order = append(s.order, imp.Path)
		}
	}
	return s, nil
}

func (s *importSet) has(importPath string) bool {
	_, ok := s.byPath[importPath]
	return ok
}

func (s *importSet) local(importPath, def string) string {
	if n, ok := s.byPath[importPath]; ok {
		return n
	}
	return def
}

func (s *importSet) add(imp Import) {
	if s.has(imp.Path) {
		return
	}
	name := imp.Name
	if name == "" {
		name = path.Base(imp.Path)
	}
	s.byPath[imp.Path] = name
	s.order = append(s.order, imp.Path)
}

// selectFor returns the imports the generated file needs: the forced ones, plus
// the route file's imports whose name the emitted code actually mentions.
func (s *importSet) selectFor(code string, force map[string]bool) []importLine {
	var out []importLine
	for _, p := range s.order {
		name := s.byPath[p]
		keep := force[p] || name == "_" || name == "." || mentions(code, name)
		if !keep {
			continue
		}
		line := importLine{path: p}
		if name != path.Base(p) {
			line.name = name
		}
		out = append(out, line)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

type importLine struct {
	name string
	path string
}

// rewriteLines points generated imports at the app copy, dropping duplicates
// that the rewrite may create.
func rewriteLines(lines []importLine, rewrite func(string) string) []importLine {
	seen := map[string]bool{}
	out := make([]importLine, 0, len(lines))
	for _, l := range lines {
		np := rewrite(l.path)
		if np != l.path {
			if l.name == path.Base(l.path) {
				l.name = ""
			}
			l.path = np
		}
		if seen[l.path] {
			continue
		}
		seen[l.path] = true
		out = append(out, l)
	}
	return out
}

func writeImports(b *strings.Builder, lines []importLine) {
	var std, other []importLine
	for _, l := range lines {
		if isStdPath(l.path) {
			std = append(std, l)
			continue
		}
		other = append(other, l)
	}
	b.WriteString("import (\n")
	for _, l := range std {
		b.WriteString("\t" + importSpec(l) + "\n")
	}
	if len(std) > 0 && len(other) > 0 {
		b.WriteString("\n")
	}
	for _, l := range other {
		b.WriteString("\t" + importSpec(l) + "\n")
	}
	b.WriteString(")\n\n")
}

func importSpec(l importLine) string {
	if l.name == "" || l.name == path.Base(l.path) {
		return fmt.Sprintf("%q", l.path)
	}
	return l.name + " " + fmt.Sprintf("%q", l.path)
}

// isStdPath reports whether an import path has no dot in its first segment,
// which is how the standard library is told apart from module paths.
func isStdPath(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return !strings.Contains(first, ".")
}

// mentions reports whether name appears in code as a whole identifier.
func mentions(code, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(code[i:], name)
		if j < 0 {
			return false
		}
		at := i + j
		before := at == 0 || !isIdentByte(code[at-1])
		end := at + len(name)
		after := end == len(code) || !isIdentByte(code[end])
		if before && after {
			return true
		}
		i = at + 1
	}
}

func isIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func formatSource(src string) ([]byte, error) {
	out, err := format.Source([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("routegen: format generated source: %w\n%s", err, src)
	}
	return out, nil
}

// classifyReturns validates the return shape and reports whether it is a
// core.Response passthrough (as opposed to a view to render).
func classifyReturns(h Handler) (response bool, err error) {
	switch len(h.Return) {
	case 0:
		return false, fmt.Errorf("handler must return a value (a view struct or core.Response)")
	case 1, 2:
	default:
		return false, fmt.Errorf("handler returns %d values; want 1 or 2", len(h.Return))
	}
	if len(h.Return) == 2 && h.Return[1] != "error" {
		return false, fmt.Errorf("second return must be error, got %q", h.Return[1])
	}
	first := h.Return[0]
	if isResponseType(first) {
		return true, nil
	}
	if first == "error" {
		return false, fmt.Errorf("handler cannot return only error")
	}
	if h.Method == "DELETE" && h.View == "" {
		return false, fmt.Errorf("DELETE handlers must return core.Response (or set //cozy:view)")
	}
	return false, nil
}

func isResponseType(typ string) bool {
	t := strings.TrimPrefix(typ, "*")
	return t == "Response" || strings.HasSuffix(t, ".Response")
}

func templateName(r Route, h Handler, relDir string) (string, error) {
	if h.View != "" {
		return h.View, nil
	}
	member := path.Base(r.File) != "index.go"
	var action string
	switch h.Method {
	case "GET", "POST":
		action = "index"
		if member {
			action = "show"
		}
	case "PUT", "PATCH":
		action = "edit"
	default:
		return "", fmt.Errorf("routegen: %s %s: no template convention for %s (set //cozy:view)", r.File, h.Func, h.Method)
	}
	if relDir == "" {
		return action, nil
	}
	return relDir + "/" + action, nil
}

// templateDir maps a route dir to a template dir, using param names for
// bracketed segments ([id] -> id).
func methodFunc(method string) string {
	switch method {
	case "GET":
		return "Get"
	case "POST":
		return "Post"
	case "PUT":
		return "Put"
	case "PATCH":
		return "Patch"
	case "DELETE":
		return "Delete"
	}
	return "Handle"
}

func routeRelDir(file string) string {
	dir := path.Dir(file)
	if dir == "." {
		return ""
	}
	return dir
}

func importPath(module, routesDir, relDir string) string {
	p := module + "/" + routesDir
	if relDir != "" {
		p += "/" + relDir
	}
	return p
}
