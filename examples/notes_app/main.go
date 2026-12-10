// Command notes_app is cozy-mug's reference application. It is deliberately the
// "after" picture: it boots through the convenience layer (app.Run, ADR 0024),
// declares its data model once (0016), and grows as the file-route/codegen DX
// lands. Keep it compiling and runnable at every step; each framework change
// should let this app get a little smaller or a little more conventional.
package main

import (
	"embed"
	"log"

	"github.com/lalithaar/cozy-mug/app"
	"github.com/lalithaar/cozy-mug/data"
)

//go:embed views
var assets embed.FS

func main() {
	st := &store{}

	// app.Run owns the DB, the server, timeouts, and graceful shutdown. In dev it
	// auto-applies the model-derived schema (0023); production uses cozy migrate.
	if err := app.Run(app.RunConfig{
		Assets: assets,
		UI:     true, // default components + /static/ui/base.css
		Models: []any{(*Note)(nil)},
		OnDB:   func(db *data.DB) { st.db = db },
		Seed:   st.seed,
		Routes: st.register,
	}); err != nil {
		log.Fatal(err)
	}
}
