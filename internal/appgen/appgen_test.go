package appgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccessor(t *testing.T) {
	cases := []struct {
		table string
		want  string
	}{
		{"notes", "Notes"},
		{"note_tags", "NoteTags"},
		{"api", "Api"},
		{"api_keys", "ApiKeys"},
	}
	for _, c := range cases {
		got, err := Accessor(c.table)
		if err != nil || got != c.want {
			t.Errorf("Accessor(%q) = %q, %v; want %q", c.table, got, err, c.want)
		}
	}

	bad := []string{"2024_notes", "notes-v2", "notes__tags", "Tx", "Context"}
	for _, table := range bad {
		if _, err := Accessor(table); err == nil {
			t.Errorf("Accessor(%q) should fail", table)
		}
	}
}

func writeApp(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	files["go.mod"] = "module example.com/app\n\ngo 1.23\n"
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func model(tag, typ, extra string) string {
	return "package models\n\nimport \"github.com/lalithaar/cozy-mug/data\"\n\n" +
		"type " + typ + " struct {\n\tdata.Model `db:\"" + tag + "\"`\n\tID int64 `db:\"id auto\"`\n" + extra + "}\n"
}

func TestRenderHandle(t *testing.T) {
	root := writeApp(t, map[string]string{
		"models/note.go": model("notes", "Note", "\tTitle string `db:\"title\"`\n"),
		"models/tag.go":  model("note_tags", "NoteTag", ""),
	})
	models, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %+v", models)
	}

	src, err := Render(models)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"package appdb",
		`"example.com/app/models"`,
		"NoteTags *data.ScopedTable[models.NoteTag]",
		"Notes    *data.ScopedTable[models.Note]",
		"func With(app *data.DB, ctx context.Context) DB",
		"NoteTags: data.Scoped[models.NoteTag](s),",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("handle missing %q\n---\n%s", want, src)
		}
	}

	again, err := Render(models)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(src) {
		t.Error("handle output is not deterministic")
	}
}

func TestRenderEmpty(t *testing.T) {
	root := writeApp(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	models, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	src, err := Render(models)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "return DB{Scope: s}") {
		t.Fatalf("empty app should still generate a handle:\n%s", src)
	}
}

func TestRenderErrors(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name: "package main",
			files: map[string]string{
				"main.go": "package main\n\nimport \"github.com/lalithaar/cozy-mug/data\"\n\n" +
					"type Note struct {\n\tdata.Model `db:\"notes\"`\n\tID int64 `db:\"id auto\"`\n}\n",
			},
			want: "package main",
		},
		{
			name: "one table twice",
			files: map[string]string{
				"models/a.go": model("notes", "Note", ""),
				"models/b.go": model("notes", "Memo", ""),
			},
			want: "two models declare table",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := writeApp(t, c.files)
			models, err := Scan(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Render(models); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v; want %q", err, c.want)
			}
		})
	}
}

func TestScanSkipsTestFiles(t *testing.T) {
	root := writeApp(t, map[string]string{
		"models/note.go":      model("notes", "Note", ""),
		"models/note_test.go": model("test_notes", "TestNote", ""),
	})
	models, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Table != "notes" {
		t.Fatalf("models = %+v", models)
	}
}
