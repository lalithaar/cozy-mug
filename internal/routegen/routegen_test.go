package routegen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, src string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findRoute(t *testing.T, routes []Route, pattern string) Route {
	t.Helper()
	for _, r := range routes {
		if r.Pattern == pattern {
			return r
		}
	}
	t.Fatalf("no route for pattern %q in %+v", pattern, routes)
	return Route{}
}

func TestScanBasic(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", "package routes\n\nfunc Get() HomeView { return HomeView{} }\n")
	write(t, root, "notes/index.go", "package notes\n\nfunc Post(input NoteForm) NoteView { return NoteView{} }\n")
	write(t, root, "notes/[id].go", `package notes

func Get(id int64) NoteView { return NoteView{} }
func Delete(id int64) Result { return Result{} }
`)

	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 3 {
		t.Fatalf("got %d routes: %+v", len(routes), routes)
	}

	home := findRoute(t, routes, "/")
	if len(home.Handlers) != 1 || home.Handlers[0].Method != "GET" {
		t.Fatalf("home handlers = %+v", home.Handlers)
	}

	coll := findRoute(t, routes, "/notes")
	if len(coll.Handlers) != 1 || coll.Handlers[0].Method != "POST" {
		t.Fatalf("collection handlers = %+v", coll.Handlers)
	}
	if got := coll.Handlers[0].Params; len(got) != 1 || got[0].Name != "input" || got[0].Type != "NoteForm" {
		t.Fatalf("collection params = %+v", got)
	}

	member := findRoute(t, routes, "/notes/{id}")
	if len(member.PathParams) != 1 || member.PathParams[0].Name != "id" {
		t.Fatalf("member path params = %+v", member.PathParams)
	}
	if len(member.Handlers) != 2 {
		t.Fatalf("member handlers = %+v", member.Handlers)
	}
	if member.Handlers[0].Method != "GET" || member.Handlers[1].Method != "DELETE" {
		t.Fatalf("member handlers = %+v", member.Handlers)
	}
	if p := member.Handlers[0].Params; len(p) != 1 || p[0].Name != "id" || p[0].Type != "int64" {
		t.Fatalf("member Get params = %+v", p)
	}
	if got := member.Handlers[0].Return; len(got) != 1 || got[0] != "NoteView" {
		t.Fatalf("member Get return = %+v", got)
	}
}

func TestScanNestedAndBuildTag(t *testing.T) {
	root := t.TempDir()
	write(t, root, "admin/users/index.go", `//go:build cozygen

package users

func Get() string { return "" }
`)
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	r := findRoute(t, routes, "/admin/users")
	if r.Package != "users" || r.File != "admin/users/index.go" {
		t.Fatalf("route = %+v", r)
	}
}

func TestScanParamDir(t *testing.T) {
	root := t.TempDir()
	write(t, root, "users/[id]/posts/index.go", "package posts\n\nfunc Get(id string) R { var r R; return r }\n")
	routes, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	r := findRoute(t, routes, "/users/{id}/posts")
	if len(r.PathParams) != 1 || r.PathParams[0].Name != "id" {
		t.Fatalf("path params = %+v", r.PathParams)
	}
}

func TestScanUnsupportedFile(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/edit.go", "package notes\n\nfunc Get() R { var r R; return r }\n")
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "unsupported route file") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanMissingPathParam(t *testing.T) {
	root := t.TempDir()
	write(t, root, "[id].go", "package routes\n\nfunc Get() R { var r R; return r }\n")
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "missing path parameter") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanBadParamType(t *testing.T) {
	root := t.TempDir()
	write(t, root, "[id].go", "package routes\n\nfunc Get(id float64) R { var r R; return r }\n")
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanWrongPackageName(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes/index.go", "package wrong\n\nfunc Get() R { var r R; return r }\n")
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "expected package") {
		t.Fatalf("err = %v", err)
	}
}

func TestScanDuplicateVerb(t *testing.T) {
	root := t.TempDir()
	write(t, root, "index.go", "package routes\n\nfunc Get() R { var r R; return r }\nfunc Get() R { var r R; return r }\n")
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("err = %v", err)
	}
}

// TestNotesAppRoutes ties the scanner to the reference app's declared target
// routes so the example and the tool stay in sync.
func TestNotesAppRoutes(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "notes_app", "routes")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("notes_app routes not present")
	}
	routes, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/", "/notes", "/notes/{id}"}
	patterns := make([]string, len(routes))
	for i, r := range routes {
		patterns[i] = r.Pattern
	}
	if strings.Join(patterns, ",") != strings.Join(want, ",") {
		t.Fatalf("patterns = %v, want %v", patterns, want)
	}
}
