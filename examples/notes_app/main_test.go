package main

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/lalithaar/cozy-mug/app"
	"github.com/lalithaar/cozy-mug/data"
	cozygen "github.com/lalithaar/cozy-mug/examples/notes_app/gen"
	"github.com/lalithaar/cozy-mug/examples/notes_app/models"
	"github.com/lalithaar/cozy-mug/router"
	"github.com/lalithaar/cozy-mug/session"
)

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// newTestServer wires the app exactly as main does, but in-process over an
// in-memory database: generated routes, sessions + CSRF, flash, dev auto-schema
// and the seed. The tests then drive the same path the server runs.
func newTestServer(t *testing.T) (*httptest.Server, *data.DB) {
	t.Helper()
	ctx := context.Background()

	db, err := data.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	sess, err := session.NewStore(db, session.Options{})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if err := sess.EnsureSchema(ctx); err != nil {
		t.Fatalf("session schema: %v", err)
	}

	a, err := app.New(app.Config{
		Assets:      assets,
		DB:          db,
		Routes:      func(r *router.Router) { cozygen.Register(r, db) },
		Dev:         true,
		UI:          true,
		Funcs:       app.DefaultFuncs(),
		Session:     sess,
		Flash:       true,
		Models:      []any{(*models.Note)(nil)},
		AutoMigrate: true,
	})
	if err != nil {
		t.Fatalf("app: %v", err)
	}
	if err := seed(ctx, db); err != nil {
		t.Fatalf("seed: %v", err)
	}

	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv, db
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("jar: %v", err)
	}
	return &http.Client{Jar: jar}
}

func get(t *testing.T, c *http.Client, u string) (int, string) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func post(t *testing.T, c *http.Client, u string, form url.Values) (int, string) {
	t.Helper()
	resp, err := c.PostForm(u, form)
	if err != nil {
		t.Fatalf("POST %s: %v", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func csrfToken(t *testing.T, body string) string {
	t.Helper()
	m := csrfRe.FindStringSubmatch(body)
	if len(m) < 2 {
		t.Fatalf("no csrf token in body:\n%s", body)
	}
	return m[1]
}

func TestIndexListsSeedNotes(t *testing.T) {
	srv, _ := newTestServer(t)
	code, body := get(t, newClient(t), srv.URL+"/")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "First note") {
		t.Fatalf("missing seeded note:\n%s", body)
	}
}

func TestShowNote(t *testing.T) {
	srv, _ := newTestServer(t)
	code, body := get(t, newClient(t), srv.URL+"/notes/1")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "First note") {
		t.Fatalf("missing note body:\n%s", body)
	}
}

func TestShowMissingNoteIs404(t *testing.T) {
	srv, _ := newTestServer(t)
	code, _ := get(t, newClient(t), srv.URL+"/notes/9999")
	if code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", code)
	}
}

func TestCreateRejectsMissingCSRF(t *testing.T) {
	srv, _ := newTestServer(t)
	code, _ := post(t, newClient(t), srv.URL+"/notes", url.Values{"title": {"x"}})
	if code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", code)
	}
}

func TestCreateRejectsShortTitle(t *testing.T) {
	srv, db := newTestServer(t)
	c := newClient(t)
	_, body := get(t, c, srv.URL+"/")
	token := csrfToken(t, body)

	code, body := post(t, c, srv.URL+"/notes", url.Values{"csrf": {token}, "title": {"x"}})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", code)
	}
	if !strings.Contains(body, "Notes") {
		t.Fatalf("invalid form should re-render the page:\n%s", body)
	}

	n, err := data.Scoped[models.Note](db.With(context.Background())).Count()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 { // the two seeded rows only
		t.Fatalf("invalid note was saved: %d rows", n)
	}
}

func TestCreateThenDelete(t *testing.T) {
	srv, db := newTestServer(t)
	c := newClient(t)

	_, body := get(t, c, srv.URL+"/")
	token := csrfToken(t, body)

	code, body := post(t, c, srv.URL+"/notes", url.Values{
		"csrf":  {token},
		"title": {"A brand new note"},
		"body":  {"hello"},
	})
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "A brand new note") {
		t.Fatalf("created note missing from the list:\n%s", body)
	}

	ctx := context.Background()
	n, err := data.Scoped[models.Note](db.With(ctx)).FindBy(models.NoteCols.Title, "A brand new note")
	if err != nil {
		t.Fatalf("find created: %v", err)
	}

	_, body = get(t, c, srv.URL+"/")
	token = csrfToken(t, body)
	code, _ = post(t, c, srv.URL+"/notes/"+strconv.FormatInt(n.ID, 10), url.Values{"csrf": {token}})
	if code != http.StatusOK { // client follows the 303 to /
		t.Fatalf("delete status = %d", code)
	}

	code, _ = get(t, c, srv.URL+"/notes/"+strconv.FormatInt(n.ID, 10))
	if code != http.StatusNotFound {
		t.Fatalf("note still reachable after delete: %d", code)
	}
}
