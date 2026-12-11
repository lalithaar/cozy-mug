package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lalithaar/cozy-mug/internal/routegen"
)

func TestRewriteImport(t *testing.T) {
	root := appCopy{module: "example.com/app", dirName: "app", appRel: ""}
	nested := appCopy{module: "example.com/mod", dirName: "app", appRel: "examples/app"}

	cases := []struct {
		copy appCopy
		in   string
		want string
		ok   bool
	}{
		{root, "example.com/app/models", "example.com/app/gen/app/models", true},
		{root, "example.com/app", "example.com/app/gen/app", true},
		{root, "example.com/app/routes/notes", "example.com/app/gen/app/routes/notes", true},
		{root, "example.com/app/gen", "", false},
		{root, "example.com/app/gen/app/models", "", false},
		{root, "example.com/application/models", "", false},
		{root, "net/http", "", false},
		{nested, "example.com/mod/examples/app/models", "example.com/mod/examples/app/gen/app/models", true},
		{nested, "example.com/mod/models", "", false},
	}
	for _, tc := range cases {
		got, ok := tc.copy.rewriteImport(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%+v rewriteImport(%q) = %q, %v; want %q, %v", tc.copy, tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestStripCozygenTag(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "go:build and +build",
			in:   "//go:build cozygen\n// +build cozygen\n\npackage main\n\nvar tools = true\n",
			want: "package main\n\nvar tools = true\n",
		},
		{
			name: "combined constraint",
			in:   "//go:build cozygen && linux\n\npackage routes\n",
			want: "package routes\n",
		},
		{
			name: "no tag",
			in:   "// Command app.\npackage main\n",
			want: "// Command app.\npackage main\n",
		},
		{
			name: "cozygen in body comment",
			in:   "package main\n\n// cozygen is the tag we talk about in prose.\nvar x = 1\n",
			want: "package main\n\n// cozygen is the tag we talk about in prose.\nvar x = 1\n",
		},
	}
	for _, tc := range cases {
		if got := string(stripCozygenTag([]byte(tc.in))); got != tc.want {
			t.Errorf("%s: stripCozygenTag:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// A copied file is output, so the generation step must not run again from inside
// gen/app and nest a second copy under gen/app/gen.
func TestStripGenerateDirective(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "directive above embed",
			in:   "package main\n\n//go:generate go run ./cmd/cozy routes --gen routes\n\n//go:embed views\nvar assets embed.FS\n",
			want: "package main\n\n\n//go:embed views\nvar assets embed.FS\n",
		},
		{
			name: "indented directive",
			in:   "package main\n\n\t//go:generate go vet ./...\nvar x = 1\n",
			want: "package main\n\nvar x = 1\n",
		},
		{
			name: "prose mention stays",
			in:   "package main\n\n// The //go:generate line lives in routes.go.\nvar x = 1\n",
			want: "package main\n\n// The //go:generate line lives in routes.go.\nvar x = 1\n",
		},
		{
			name: "no directive",
			in:   "package main\n\nvar x = 1\n",
			want: "package main\n\nvar x = 1\n",
		},
	}
	for _, tc := range cases {
		if got := string(stripGenerateDirective([]byte(tc.in))); got != tc.want {
			t.Errorf("%s: stripGenerateDirective:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// The rewrite changes import strings only: a comment or a string literal that
// names the source path stays byte for byte.
func TestRewriteImportPathsEditsImportsOnly(t *testing.T) {
	c := appCopy{module: "example.com/app", dirName: "app"}
	src := `// Package main mentions example.com/app/models in prose.
package main

import (
	"embed"

	"example.com/app/models"
)

const path = "example.com/app/models"

//go:embed views
var assets embed.FS
`
	got, err := rewriteImportPaths("main.go", []byte(src), c)
	if err != nil {
		t.Fatal(err)
	}
	out := string(got)
	if !strings.Contains(out, `"example.com/app/gen/app/models"`) {
		t.Errorf("import was not rewritten:\n%s", out)
	}
	if !strings.Contains(out, "// Package main mentions example.com/app/models in prose.") {
		t.Errorf("doc comment changed:\n%s", out)
	}
	if !strings.Contains(out, `const path = "example.com/app/models"`) {
		t.Errorf("string literal changed:\n%s", out)
	}
	if !strings.Contains(out, "//go:embed views") {
		t.Errorf("directive changed:\n%s", out)
	}
}

func testTree() map[string]string {
	return map[string]string{
		"main.go": `// Command app is the fixture.
package main

import (
	"embed"

	"example.com/app/models"
)

//go:embed views
var assets embed.FS

func main() { _ = models.Note{}; _ = assets }
`,
		"tools.go":       "//go:build cozygen\n// +build cozygen\n\npackage main\n\nvar tools = true\n",
		"seed.go":        "package main\n\nvar seed = true\n",
		"main_test.go":   "package main\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n",
		"models/note.go": "package models\n\ntype Note struct{}\n",
		"routes/index.go": "//go:build cozygen\n\npackage routes\n\n" +
			"func Get() int { return 1 }\n",
		"routes/notes/index.go":     "//go:build cozygen\n\npackage notes\n\nfunc Get() int { return 2 }\n",
		"routes/notes/views.go":     "package notes\n\nimport \"example.com/app/models\"\n\nvar Note models.Note\n",
		"routes/notes/zz_gen.go":    "package notes\n\n// stale generated adapter in the source tree\n",
		"views/home.html":           "<h1>home</h1>\n",
		"views/notes/index.html":    "<h1>notes</h1>\n",
		"migrations/0001_init.sql":  "CREATE TABLE notes (id INTEGER PRIMARY KEY);\n",
		"testdata/fixture.txt":      "fixture\n",
		"vendor/dep/dep.go":         "package dep\n",
		"node_modules/pkg/index.js": "console.log(1)\n",
		".cache/x.go":               "package cache\n",
		"_scratch/x.go":             "package scratch\n",
		"gen/routes_gen.go":         "package cozygen\n",
	}
}

func testCopy(root string) appCopy {
	return appCopy{
		appRoot:   root,
		genRoot:   filepath.Join(root, "gen"),
		module:    "example.com/app",
		appRel:    "",
		dirName:   "app",
		routesRel: "routes",
		inputs:    []string{"routes/index.go", "routes/notes/index.go"},
		copies: []routegen.Copy{
			{Path: "zz_gen.go", Src: []byte("package routes\n\n// adapter\n")},
			{Path: "notes/zz_gen.go", Src: []byte("package notes\n\n// adapter\n")},
		},
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWriteAppCopy(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())

	// Output from an older run must not survive a rebuild.
	writeTree(t, root, map[string]string{"gen/app/old.go": "package main\n"})

	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}

	copyDir := filepath.Join(root, "gen", "app")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(copyDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read copied %s: %v", rel, err)
		}
		return string(b)
	}

	main := read("main.go")
	if !strings.Contains(main, `"example.com/app/gen/app/models"`) {
		t.Errorf("main.go import not rewritten to the copy:\n%s", main)
	}
	if strings.Contains(main, `"example.com/app/models"`) {
		t.Errorf("main.go still imports the source package:\n%s", main)
	}
	if !strings.Contains(main, "// Command app is the fixture.") || !strings.Contains(main, "//go:embed views") {
		t.Errorf("main.go lost comments or directives:\n%s", main)
	}

	if got := read("tools.go"); strings.Contains(got, "cozygen") {
		t.Errorf("copied file kept the cozygen constraint:\n%s", got)
	}

	views := read("routes/notes/views.go")
	if !strings.Contains(views, `"example.com/app/gen/app/models"`) {
		t.Errorf("view file import not rewritten:\n%s", views)
	}

	if got := read("views/home.html"); got != "<h1>home</h1>\n" {
		t.Errorf("template not copied byte for byte: %q", got)
	}
	if got := read(filepath.ToSlash("routes/notes/zz_gen.go")); got != "package notes\n\n// adapter\n" {
		t.Errorf("adapter not written: %q", got)
	}
	if _, err := os.Stat(filepath.Join(copyDir, "old.go")); !os.IsNotExist(err) {
		t.Errorf("stale file from an older run survived: %v", err)
	}

	// Generator input route files are replaced by their directory adapter.
	for _, rel := range []string{"routes/index.go", "routes/notes/index.go"} {
		if _, err := os.Stat(filepath.Join(copyDir, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("route input %s was copied (it must be replaced by the adapter)", rel)
		}
	}

	// These belong to the source tree, not to the compiled copy.
	for _, rel := range []string{
		"main_test.go", "migrations", "testdata", "vendor",
		"node_modules", ".cache", "_scratch",
	} {
		if _, err := os.Stat(filepath.Join(copyDir, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s was copied; it is excluded", rel)
		}
	}

	if _, err := os.Stat(filepath.Join(copyDir, digestFile)); err != nil {
		t.Errorf("manifest missing: %v", err)
	}
}

// The copy must never write into the source tree: the route inputs, the old
// adapter and every other source file keep their bytes.
func TestWriteAppCopyLeavesSourceUntouched(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	before := snapshotTreeOf(t, root)

	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}

	after := snapshotTreeOf(t, root)
	for rel, want := range before {
		if got, ok := after[rel]; !ok {
			t.Errorf("source file disappeared: %s", rel)
		} else if got != want {
			t.Errorf("source file changed: %s", rel)
		}
	}
	for rel := range after {
		if strings.HasPrefix(rel, "gen/app/") {
			continue
		}
		if _, ok := before[rel]; !ok {
			t.Errorf("generation created %s outside gen/app", rel)
		}
	}
}

func TestCopyIsFreshAfterGeneration(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}
	if err := checkFresh(root); err != nil {
		t.Fatalf("fresh copy reported stale: %v", err)
	}
}

func TestCopyGoesStaleWhenSourceChanges(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}

	writeTree(t, root, map[string]string{
		"routes/notes/index.go": "//go:build cozygen\n\npackage notes\n\nfunc Get() int { return 3 }\n",
	})
	err := checkFresh(root)
	if err == nil {
		t.Fatal("edited route input did not make the copy stale")
	}
	if !strings.Contains(err.Error(), "routes/notes/index.go") || !strings.Contains(err.Error(), "stale") {
		t.Errorf("stale error does not name the file and the problem: %v", err)
	}

	// Regeneration clears it.
	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}
	if err := checkFresh(root); err != nil {
		t.Fatalf("copy still stale after regeneration: %v", err)
	}
}

func TestCopyGoesStaleWhenSourceFileIsAdded(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}

	writeTree(t, root, map[string]string{"routes/extra.go": "//go:build cozygen\n\npackage routes\n"})
	err := checkFresh(root)
	if err == nil {
		t.Fatal("added source file did not make the copy stale")
	}
	if !strings.Contains(err.Error(), "routes/extra.go") {
		t.Errorf("stale error does not name the new file: %v", err)
	}
}

func TestCopyWithoutManifestIsStale(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	if _, err := writeAppCopy(testCopy(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "gen", "app", digestFile)); err != nil {
		t.Fatal(err)
	}
	if err := checkFresh(root); err == nil {
		t.Fatal("copy with no manifest reported fresh")
	}
}

// A project that is not on file routes has no gen/app, so there is nothing to
// check and dev must not stop.
func TestNoCopyIsNotStale(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"main.go": "package main\n"})
	if err := checkFresh(root); err != nil {
		t.Fatalf("app without a copy reported stale: %v", err)
	}
}

func TestManifestIsStable(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, testTree())
	c := testCopy(root)
	if _, err := writeAppCopy(c); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(root, "gen", "app", digestFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writeAppCopy(c); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(filepath.Join(root, "gen", "app", digestFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("manifest changed on a rerun:\n%s\n---\n%s", first, second)
	}
}

// snapshotTreeOf reads every file under root; tests use it to prove that a
// generation run wrote nothing outside gen/app.
func snapshotTreeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
