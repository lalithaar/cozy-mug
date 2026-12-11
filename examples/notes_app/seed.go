package main

import (
	"context"

	"github.com/lalithaar/cozy-mug/data"
	"github.com/lalithaar/cozy-mug/examples/notes_app/models"
)

// seed fills demo rows when the table is empty. Schema is not its job: dev
// auto-migrate (0023) or `cozy migrate` creates the table first.
func seed(ctx context.Context, db *data.DB) error {
	notes := data.Scoped[models.Note](db.With(ctx))
	n, err := notes.Count()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for _, m := range []models.Note{
		{Title: "First note", Body: "Hello from the cozy-mug reference app."},
		{Title: "Second note", Body: "Frugal and server-rendered.\nNo build step."},
	} {
		if err := notes.Save(&m); err != nil {
			return err
		}
	}
	return nil
}
