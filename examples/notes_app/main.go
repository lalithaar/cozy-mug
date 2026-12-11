// Command notes_app is cozy-mug's reference application. It is deliberately the
// "after" picture: it boots through the convenience layer (app.Run), declares
// its data model once (models.Note), and serves file routes through the
// generated registration (ADR 0024). Keep it compiling and runnable at every
// step.
package main

import (
	"embed"
	"log"

	"github.com/lalithaar/cozy-mug/app"
	"github.com/lalithaar/cozy-mug/data"
	"github.com/lalithaar/cozy-mug/router"

	cozygen "github.com/lalithaar/cozy-mug/examples/notes_app/gen"
	"github.com/lalithaar/cozy-mug/examples/notes_app/models"
)

//go:generate go run github.com/lalithaar/cozy-mug/cmd/cozy routes --gen routes

//go:embed views
var assets embed.FS

func main() {
	// app.Run owns the DB, the server, timeouts, and graceful shutdown. In dev it
	// auto-applies the model-derived schema (0023); production uses cozy migrate.
	var db *data.DB

	err := app.Run(app.RunConfig{
		Assets: assets,
		UI:     true, // default components + /static/ui/base.css
		Models: []any{(*models.Note)(nil)},
		OnDB:   func(h *data.DB) { db = h },
		Seed:   seed,
		Routes: func(r *router.Router) { cozygen.Register(r, db) },
	})
	if err != nil {
		log.Fatal(err)
	}
}
