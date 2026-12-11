package main

import (
	"github.com/lalithaar/cozy-mug/internal/appgen"
)

// modelSpec is a parsed model declaration discovered from Go source. The scan
// itself lives in internal/appgen, which also renders the generated data handle,
// so the adapter and the migration SQL cannot disagree about a model.
type modelSpec = appgen.Model

// colSpec is one parsed column of a model.
type colSpec = appgen.Column

// findModels walks srcDir and returns every model declaration, one per table:
// the migration renderer emits one CREATE TABLE per table, so the first
// declaration of a table wins. Render (the generated handle) rejects the
// duplicate instead of picking one.
func findModels(srcDir string) ([]modelSpec, error) {
	models, err := appgen.Scan(srcDir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]modelSpec, 0, len(models))
	for _, m := range models {
		if seen[m.Table] {
			continue
		}
		seen[m.Table] = true
		out = append(out, m)
	}
	return out, nil
}

func renderDDL(spec modelSpec, dialect string) string {
	return appgen.RenderDDL(spec, dialect)
}

func renderMigration(specs []modelSpec, dialect string) string {
	return appgen.RenderMigration(specs, dialect)
}
