package notes

import (
	"github.com/lalithaar/cozy-mug/core"
	"github.com/lalithaar/cozy-mug/examples/notes_app/models"
	"github.com/lalithaar/cozy-mug/form"
)

// IndexView is the collection page: the list plus the create form. The embedded
// core.Globals gives the template .URL and .CSRF (0006).
type IndexView struct {
	core.Globals
	Notes []models.Note
	Form  *form.Form[models.Note]
}

// NoteView is the show page.
type NoteView struct {
	core.Globals
	Note models.Note
}
