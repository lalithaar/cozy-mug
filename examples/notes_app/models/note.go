// Package models holds the app's data models. One struct per table is the
// single source of truth (0016): schema, CRUD SQL, timestamps and the
// optimistic-lock version all come from the declaration below.
package models

import (
	"time"

	"github.com/lalithaar/cozy-mug/data"
)

// Note is one row of the notes table.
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
var NoteCols = struct {
	ID, Title, Body data.Col
}{
	ID:    data.C[Note]("id"),
	Title: data.C[Note]("title"),
	Body:  data.C[Note]("body"),
}
