package routegen

import (
	"strings"
	"testing"
)

// TestEmitCopyImportRoot checks the app-copy shape: the aggregate imports the
// copied route packages, and an adapter import of an app package is rewritten to
// the copy, so the copy never names a source package.
func TestEmitCopyImportRoot(t *testing.T) {
	routes := []Route{{
		Pattern: "/notes",
		File:    "notes/index.go",
		Package: "notes",
		Handlers: []Handler{{
			Func:       "Get",
			Method:     "GET",
			Return:     []string{"NotesView"},
			ResultText: " NotesView",
			BodyText:   "{\n\treturn NotesView{Note: models.Note{}}\n}",
		}},
		Imports: []Import{{Path: "example.com/app/models"}},
	}}

	agg, copies, err := Emit(routes, Options{
		Module:         "example.com/app",
		RoutesDir:      "routes",
		Package:        "cozygen",
		HandlePath:     "example.com/app/gen/appdb",
		CopyImportRoot: "example.com/app/gen/app/routes",
		RewriteImport: func(p string) string {
			if p == "example.com/app/models" {
				return "example.com/app/gen/app/models"
			}
			return p
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(agg), `"example.com/app/gen/app/routes/notes"`) {
		t.Errorf("aggregate does not import the copied route package:\n%s", agg)
	}
	if strings.Contains(string(agg), `"example.com/app/routes`) {
		t.Errorf("aggregate imports the source route package:\n%s", agg)
	}

	if len(copies) != 1 {
		t.Fatalf("copies = %d, want 1", len(copies))
	}
	src := string(copies[0].Src)
	if !strings.Contains(src, `"example.com/app/gen/app/models"`) {
		t.Errorf("adapter does not import the copied model package:\n%s", src)
	}
	if strings.Contains(src, `"example.com/app/models"`) {
		t.Errorf("adapter imports the source model package:\n%s", src)
	}
}
