//go:build cozygen

// Package notes serves one note: /notes/{id}. The file name is the path
// parameter (ADR 0024), so the directory needs no hand-written route table.
package notes

import (
	"net/http"

	"github.com/lalithaar/cozy-mug/core"
)

// Get shows one note; a missing id maps to 404 through FindOrFail.
func Get(id int64) (NoteView, error) {
	n, err := db.Notes.FindOrFail(id)
	if err != nil {
		return NoteView{}, err
	}
	return NoteView{Note: n}, nil
}

// Post deletes the note. A member file's POST is its one write action: the
// router has no form-method override, so the delete form posts here.
func Post(id int64) (core.Response, error) {
	if err := db.Notes.DeleteBy(id); err != nil {
		return nil, err
	}
	return core.Redirect(http.StatusSeeOther, "/"), nil
}
