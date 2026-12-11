package routegen

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func scanDir(t *testing.T) []Route {
	t.Helper()
	root := t.TempDir()
	write(t, root, "index.go", tagged("routes", `func Get() HomeView { return HomeView{} }`))
	write(t, root, "notes/index.go", tagged("notes", `func Post(input NoteForm) NoteIndexView {
	notes, err := db.Notes.All()
	if err != nil {
		return NoteIndexView{Err: err}
	}
	return NoteIndexView{Notes: notes}
}`))
	write(t, root, "notes/id.go", tagged("notes", `func Get(id int64) NoteView {
	n, err := db.Notes.FindOrFail(id)
	if err != nil {
		return NoteView{Err: err}
	}
	return NoteView{Note: n}
}

func Delete(id int64) core.Response {
	return core.Redirect(303, "/notes")
}`))
	write(t, root, "admin/index.go", tagged("admin", `//cozy:view admin/home
func Get() AdminView { return AdminView{} }`))

	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

func parseOK(t *testing.T, name string, src []byte) {
	t.Helper()
	if _, err := parser.ParseFile(token.NewFileSet(), name, src, parser.AllErrors); err != nil {
		t.Fatalf("%s does not parse: %v\n%s", name, err, src)
	}
}

func copyAt(t *testing.T, copies []Copy, path string) string {
	t.Helper()
	for _, c := range copies {
		if c.Path == path {
			return string(c.Src)
		}
	}
	t.Fatalf("no generated copy for %q in %+v", path, copies)
	return ""
}

func TestEmitWritesDirClosuresAndAggregate(t *testing.T) {
	routes := scanDir(t)
	agg, copies, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	parseOK(t, "routes_gen.go", agg)
	if len(copies) != 3 {
		t.Fatalf("copies = %+v", copies)
	}

	notes := copyAt(t, copies, "notes/zz_gen.go")
	parseOK(t, "notes/zz_gen.go", []byte(notes))

	for _, want := range []string{
		"package notes",
		"func Register(r *router.Router, appDB *data.DB)",
		"db := appdb.With(appDB, c.R.Context())",
		`"example.com/app/gen/appdb"`,
		"_ = db",
		`id, err := strconv.ParseInt(c.Param("id"), 10, 64)`,
		"db.Notes.FindOrFail(id)",
		"v := func() NoteView {",
		`c.Render(http.StatusOK, "notes/show", &v)`,
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes/zz_gen.go missing %q\n---\n%s", want, notes)
		}
	}
	// Path params keep the author's name, because the body refers to them.
	if strings.Contains(notes, "idArg") {
		t.Errorf("path param should keep the author's name:\n%s", notes)
	}
	// The scope is declared by the generator, not passed as an argument.
	if strings.Contains(notes, "n0.Get(") || strings.Contains(notes, ".Get(scope") {
		t.Errorf("handler should be inlined, not called:\n%s", notes)
	}

	collSrc := notes
	if !strings.Contains(collSrc, "form.Bind[NoteForm](c)") {
		t.Errorf("form input should bind in the closure:\n%s", collSrc)
	}
	if !strings.Contains(collSrc, "input := bound.Value") {
		t.Errorf("form value should bind to the author's name:\n%s", collSrc)
	}
	if !strings.Contains(collSrc, "http.StatusUnprocessableEntity") {
		t.Errorf("invalid form should re-render as 422:\n%s", collSrc)
	}

	// A response handler becomes a passthrough of the literal.
	if !strings.Contains(collSrc, "return func() core.Response {") {
		t.Errorf("response handler should return the literal result:\n%s", collSrc)
	}

	root := copyAt(t, copies, "zz_gen.go")
	for _, want := range []string{"package routes", `c.Render(http.StatusOK, "index", &v)`} {
		if !strings.Contains(root, want) {
			t.Errorf("zz_gen.go missing %q\n---\n%s", want, root)
		}
	}

	admin := copyAt(t, copies, "admin/zz_gen.go")
	if !strings.Contains(admin, `c.Render(http.StatusOK, "admin/home", &v)`) {
		t.Errorf("view directive lost:\n%s", admin)
	}

	aggSrc := string(agg)
	for _, want := range []string{
		"package cozygen",
		"func Register(r *router.Router, appDB *data.DB)",
		"panic(",
		`"example.com/app/routes/notes"`,
		`"example.com/app/routes/admin"`,
		"r0.Register(r, appDB)",
	} {
		if !strings.Contains(aggSrc, want) {
			t.Errorf("aggregate missing %q\n---\n%s", want, aggSrc)
		}
	}
	// Route packages are imported by the aggregate, never by the closures.
	if strings.Contains(notes, `"example.com/app/routes`) {
		t.Errorf("per-dir file should not import route packages:\n%s", notes)
	}
}

func TestEmitDeterministic(t *testing.T) {
	routes := scanDir(t)
	opts := Options{Module: "example.com/app", RoutesDir: "routes"}
	agg1, copies1, err := Emit(routes, opts)
	if err != nil {
		t.Fatal(err)
	}
	agg2, copies2, err := Emit(routes, opts)
	if err != nil {
		t.Fatal(err)
	}
	if string(agg1) != string(agg2) {
		t.Error("aggregate is not deterministic")
	}
	if len(copies1) != len(copies2) {
		t.Fatalf("copy count changed: %d vs %d", len(copies1), len(copies2))
	}
	for i := range copies1 {
		if copies1[i].Path != copies2[i].Path || string(copies1[i].Src) != string(copies2[i].Src) {
			t.Errorf("copy %q is not deterministic", copies1[i].Path)
		}
	}
}

func TestEmitResponseOnlyOmitsHTTP(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/index.go", tagged("notes", `func Post(input NoteForm) core.Response { return nil }`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	_, copies, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	src := copyAt(t, copies, "notes/zz_gen.go")
	if strings.Contains(src, `"net/http"`) {
		t.Errorf("response-only output should not import net/http:\n%s", src)
	}
}

func TestEmitKeepsImportsTheBodyUses(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/index.go", `//go:build cozygen

package notes

import (
	"fmt"

	"example.com/app/models"
)

func Get() NoteView {
	fmt.Println(models.Name)
	return NoteView{}
}
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	_, copies, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	src := copyAt(t, copies, "notes/zz_gen.go")
	for _, want := range []string{`"fmt"`, `"example.com/app/models"`} {
		if !strings.Contains(src, want) {
			t.Errorf("missing body import %s:\n%s", want, src)
		}
	}
}

func TestEmitPrunesUnusedImports(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/index.go", `//go:build cozygen

package notes

import "example.com/app/models"

func Get() NoteView { return NoteView{} }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	_, copies, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes"})
	if err != nil {
		t.Fatal(err)
	}
	src := copyAt(t, copies, "notes/zz_gen.go")
	if strings.Contains(src, "example.com/app/models") {
		t.Errorf("unused import should be pruned:\n%s", src)
	}
}

func TestEmitDeleteViewNeedsDirective(t *testing.T) {
	root := t.TempDir()
	write(t, root, "id.go", tagged("routes", `func Delete(id int64) NoteView { return NoteView{} }`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "DELETE") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmitRejectsSecondReturnNotError(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", tagged("routes", `func Get() (HomeView, string) { return HomeView{}, "" }`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "second return") {
		t.Fatalf("err = %v", err)
	}
}

// A response handler may return an error: the adapter sends it through c.Error
// and returns the response otherwise.
func TestEmitResponseWithError(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/id.go", tagged("notes", `func Post(id int64) (core.Response, error) {
	return core.Redirect(303, "/notes"), nil
}`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	_, copies, err := Emit(routes, Options{Module: "example.com/app", RoutesDir: "routes", HandlePath: "example.com/app/gen/appdb"})
	if err != nil {
		t.Fatal(err)
	}
	src := copyAt(t, copies, "notes/zz_gen.go")
	parseOK(t, "notes/zz_gen.go", []byte(src))
	for _, want := range []string{"v, err := func() (core.Response, error)", "return c.Error(err)", "return v"} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q:\n%s", want, src)
		}
	}
}

// `bound` is the generated form name, so an input param cannot take it.
func TestEmitRejectsInputNamedBound(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", tagged("routes", `func Post(bound NoteForm) V { return V{} }`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmitRejectsTwoInputs(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", tagged("routes", `func Post(a FormA, b FormB) Result { return Result{} }`))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "at most one input") {
		t.Fatalf("err = %v", err)
	}
}

func TestEmitRejectsConflictingAliases(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", `//go:build cozygen

package routes

import a "example.com/app/x"

func Get() V { _ = a.X; return V{} }
`)
	write(t, root, "id.go", `//go:build cozygen

package routes

import a "example.com/app/y"

func Get(id int64) V { _ = a.Y; return V{} }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Emit(routes, Options{Module: "m", RoutesDir: "routes"}); err == nil || !strings.Contains(err.Error(), "imported from both") {
		t.Fatalf("err = %v", err)
	}
}

func TestViewDirectiveDirect(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", tagged("routes", "//cozy:view home\nfunc Get() V { var v V; return v }"))
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := routes[0].Handlers[0].View; got != "home" {
		t.Fatalf("View = %q", got)
	}
}
