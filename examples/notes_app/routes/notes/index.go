//go:build cozygen

package notes

import "github.com/lalithaar/cozy-mug/core"

// Post creates a note from the bound form and redirects to the index. It returns
// a core.Response (the success path is a redirect).
func Post(input NoteForm) core.Response {
	return core.Redirect(303, "/")
}
