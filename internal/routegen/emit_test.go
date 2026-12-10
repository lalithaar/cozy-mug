package routegen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func scanDir(t *testing.T) []Route {
	t.Helper()
	root := t.TempDir()
	write(t, root, "index.go", `package routes

func Get() HomeView { return HomeView{} }
`)
	write(t, root, "notes/index.go", `package notes

func Post(input NoteForm) NoteIndexView { return NoteIndexView{} }
`)
	write(t, root, "notes/[id].go", `package notes

func Get(id int64) NoteView { return NoteView{} }
func Delete(id int64) core.Response { return nil }
`)
	write(t, root, "admin/index.go", `package admin

//cozy:view admin/home
func Get() AdminView { return AdminView{} }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

func TestEmitParsesAndRenders(t *testing.T) {
	src, err := Emit(scanDir(t), Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "routes_gen.go", src, parser.AllErrors); err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, src)
	}
	defer func() { _ = src }()

	got := string(src)
	for _, want := range []string{
		"package cozygen",
		"func Register(r *router.Router)",
		`"example.com/app/routes"`,
		`"example.com/app/routes/notes"`,
		`"example.com/app/routes/admin"`,
		`"net/http"`,
		`"strconv"`,
		`"github.com/lalithaar/cozy-mug/form"`,
		"strconv.ParseInt(c.Param(\"id\"), 10, 64)",
		"form.Bind[",
		".NoteForm](c)",
		"f.Value",
		"http.StatusUnprocessableEntity",
		`c.Render(status, "notes/index"`,
		`c.Render(http.StatusOK, "notes/show"`,
		`c.Render(http.StatusOK, "index"`,
		`c.Render(http.StatusOK, "admin/home"`,
		".Delete(",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated source missing %q\n---\n%s", want, got)
		}
	}
	// DELETE (a response) must not be rendered.
	if strings.Contains(got, `c.Render(http.StatusOK, "notes/delete"`) {
		t.Errorf("DELETE handler should not render:\n%s", got)
	}
}

func TestEmitResponseOnlyOmitsHTTP(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/index.go", `package notes

func Post(input NoteForm) core.Response { return nil }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	src, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	got := string(src)
	if strings.Contains(got, `"net/http"`) {
		t.Errorf("response-only output should not import net/http:\n%s", got)
	}
	if !strings.Contains(got, "return ") {
		t.Errorf("missing passthrough return:\n%s", got)
	}
}

func TestEmitDeleteViewNeedsDirective(t *testing.T) {
	root := t.TempDir()
	write(t, root, "[id].go", `package routes

func Delete(id int64) NoteView { return NoteView{} }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "DELETE") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmitRejectsSecondReturnNotError(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", `package routes

func Get() (HomeView, string) { return HomeView{}, "" }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "second return") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmitRejectsTwoInputs(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", `package routes

func Post(a FormA, b FormB) Result { return Result{} }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "at most one input") {
		t.Fatalf("err = %v", err)
	}
}

func TestViewDirectiveParsed(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", "package routes\n\n//cozy:view home\nfunc Get() V { var v V; return v }\n")
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := routes[0].Handlers[0].View; got != "home" {
		t.Fatalf("View = %q, handlers=%+v", got, routes[0].Handlers)
	}
}

func TestViewDirectiveDirect(t *testing.T) {
	cg := &ast.CommentGroup{List: []*ast.Comment{{Text: "//cozy:view home"}}}
	if got := viewDirective(cg); got != "home" {
		t.Fatalf("got %q", got)
	}
}
