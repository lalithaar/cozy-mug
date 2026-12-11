//go:build cozygen

// Package notes serves the notes collection (/notes) and one note
// (/notes/{id}). The file name is the path parameter (ADR 0024). Generated
// locals the bodies use: `db` (the request handle) and, for the form, `bound`.
package notes

import (
	"strings"

	"github.com/lalithaar/cozy-mug/examples/notes_app/models"
)

// Get lists the notes and shows the create form.
func Get() (IndexView, error) {
	notes, err := db.Notes.OrderBy(models.NoteCols.ID.Asc()).All()
	if err != nil {
		return IndexView{}, err
	}
	return IndexView{Notes: notes}, nil
}

// Post creates a note from the form and re-renders the list. When `bound` is
// invalid the adapter answers 422 and the view carries the field errors.
func Post(input models.Note) (IndexView, error) {
	notes, err := db.Notes.OrderBy(models.NoteCols.ID.Asc()).All()
	if err != nil {
		return IndexView{}, err
	}
	if !bound.Valid() {
		return IndexView{Notes: notes, Form: bound}, nil
	}

	input.Title = strings.TrimSpace(input.Title)
	input.Body = strings.TrimSpace(input.Body)
	if err := db.Notes.Save(&input); err != nil {
		return IndexView{}, err
	}

	notes, err = db.Notes.OrderBy(models.NoteCols.ID.Asc()).All()
	return IndexView{Notes: notes}, err
}
