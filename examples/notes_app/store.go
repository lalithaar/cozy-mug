package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lalithaar/cozy-mug/core"
	"github.com/lalithaar/cozy-mug/data"
	"github.com/lalithaar/cozy-mug/flash"
	"github.com/lalithaar/cozy-mug/form"
	"github.com/lalithaar/cozy-mug/router"
)

// Note is a row in the notes table. The model declaration is the single source
// of truth (0016): schema, CRUD SQL, timestamps, and the optimistic-lock version
// are all derived from it. The embedded data.Model tag names the table.
type Note struct {
	data.Model `db:"notes"`
	ID         int64     `db:"id auto"`
	Title      string    `db:"title" required:"" min:"3"`
	Body       string    `db:"body"`
	CreatedAt  time.Time `db:"created_at"`
	UpdatedAt  time.Time `db:"updated_at"`
	Version    int64     `db:"version"`
}

// NoteCols are typed column tokens so the query builder stays compile-checked.
// (cozy generate emits these; see ADR 0024.)
var NoteCols = struct {
	ID, Title, Body data.Col
}{
	ID:    data.C[Note]("id"),
	Title: data.C[Note]("title"),
	Body:  data.C[Note]("body"),
}

// store holds the app's data handle and its routes. main fills db through
// RunConfig.OnDB before routes serve.
type store struct {
	db *data.DB
}

// register wires the app's routes. Pass it as RunConfig.Routes.
func (s *store) register(r *router.Router) {
	r.Get("/", s.index).As("home")
	r.Post("/notes", s.create).As("notes.create")
	r.Get("/notes/{id}", s.show).As("note")
	r.Post("/notes/{id}/delete", s.destroy).As("notes.delete")
	r.NotFound(func(c *core.Context) core.Response { return c.Error(core.NotFound(nil)) })
}

// View models embed core.Globals so templates can build reverse URLs (.URL) and
// render the CSRF field (.CSRF).

type homeView struct {
	core.Globals
	Notes []Note
	Form  *form.Form[Note]
}

type noteView struct {
	core.Globals
	Note Note
}

func (s *store) index(c *core.Context) core.Response {
	notes, err := s.all(c)
	if err != nil {
		return c.Error(err)
	}
	return c.Render(http.StatusOK, "home", &homeView{Notes: notes})
}

// create handles the form POST. CSRF is enforced by the session middleware
// before this runs, so an invalid or missing token never reaches here.
func (s *store) create(c *core.Context) core.Response {
	f := form.Bind[Note](c)
	if !f.Valid() {
		notes, err := s.all(c)
		if err != nil {
			return c.Error(err)
		}
		return c.Render(http.StatusUnprocessableEntity, "home", &homeView{Notes: notes, Form: f})
	}

	n := f.Value
	n.Body = strings.TrimSpace(n.Body)
	// Save inserts when the primary key is zero (data convenience, 0024).
	if err := s.db.Table[Note]().Save(c.R.Context(), &n); err != nil {
		f.AddError("", "Could not save the note.")
		notes, _ := s.all(c)
		return c.Render(http.StatusUnprocessableEntity, "home", &homeView{Notes: notes, Form: f})
	}

	flash.Success(c, "Note added.")
	return core.Redirect(http.StatusSeeOther, "/")
}

func (s *store) show(c *core.Context) core.Response {
	id, err := parseID(c)
	if err != nil {
		return c.Error(err)
	}
	// FindOrFail maps a missing row to core.NotFound, which renders the 404 view.
	n, err := s.db.Table[Note]().FindOrFail(c.R.Context(), id)
	if err != nil {
		return c.Error(err)
	}
	return c.Render(http.StatusOK, "notes/show", &noteView{Note: n})
}

func (s *store) destroy(c *core.Context) core.Response {
	id, err := parseID(c)
	if err != nil {
		return c.Error(err)
	}
	if err := s.db.Table[Note]().DeleteBy(c.R.Context(), id); err != nil {
		return c.Error(err)
	}
	flash.Success(c, "Note deleted.")
	return core.Redirect(http.StatusSeeOther, "/")
}

// all is a loader: plain Go returning status-aware errors, never writing a
// response and never panicking (0007).
func (s *store) all(c *core.Context) ([]Note, error) {
	return s.db.Table[Note]().OrderBy(NoteCols.ID.Asc()).All(c.R.Context())
}

func parseID(c *core.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return 0, core.NotFound(err)
	}
	return id, nil
}

// seed fills demo rows when the table is empty. Schema is not its job.
func (s *store) seed(ctx context.Context, db *data.DB) error {
	n, err := db.Table[Note]().Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	for _, m := range []Note{
		{Title: "First note", Body: "Hello from the cozy-mug reference app."},
		{Title: "Second note", Body: "Frugal and server-rendered.\nNo build step."},
	} {
		if err := db.Table[Note]().Save(ctx, &m); err != nil {
			return err
		}
	}
	return nil
}
