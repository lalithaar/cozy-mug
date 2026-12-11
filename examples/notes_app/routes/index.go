//go:build cozygen

// Package routes is the app's home page. It forwards to the notes collection,
// so the app has one canonical URL per page (ADR 0024). The file is generator
// input; `cozy routes --gen` writes this package's adapter into the app copy
// under gen/app/routes, which is what compiles.
package routes

import (
	"net/http"

	"github.com/lalithaar/cozy-mug/core"
)

// Get sends the home URL to the notes collection.
func Get() core.Response {
	return core.Redirect(http.StatusSeeOther, "/notes")
}
