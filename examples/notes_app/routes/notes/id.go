//go:build cozygen

package notes

import "github.com/lalithaar/cozy-mug/core"

// Get shows one note; a missing id maps to 404 via FindOrFail.
func Get(id int64) NoteView {
	return NoteView{}
}

// Delete removes a note and redirects to the index.
func Delete(id int64) core.Response {
	return core.Redirect(303, "/")
}
