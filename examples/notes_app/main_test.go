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
	"github.com/lalithaar/cozy-mug/session"
)

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// newTestServer wires the app exactly as main does, but in-process over an
// in-memory database. It exercises app.New + AutoMigrate + seed + the real
// session/CSRF middleware, so the tests cover the same path the server runs.
func newTestServer(t *testing.T) (*httptest.Server, *store) {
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

	st := &store{db: db}
	a, err := app.New(app.Config{
		Assets:      assets,
		DB:          db,
		Routes:      st.register,
		Dev:         true,
		UI:          true,
		Funcs:       app.DefaultFuncs(),
		Session:     sess,
		Flash:       true,
		Models:      []any{(*Note)(nil)},
		AutoMigrate: true,
	})
	if err != nil {
		t.Fatalf("app: %v", err)
	}
	if err := st.seed(ctx, db); err != nil {
		t.Fatalf("seed: %v", err)
	}

	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv, st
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
	resp, err := newClient(t).PostForm(srv.URL+"/notes", url.Values{"title": {"x"}})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestCreateThenDelete(t *testing.T) {
	srv, st := newTestServer(t)
	c := newClient(t)

	_, body := get(t, c, srv.URL+"/")
	token := csrfToken(t, body)

	resp, err := c.PostForm(srv.URL+"/notes", url.Values{
		"csrf":  {token},
		"title": {"A brand new note"},
		"body":  {"hello"},
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK { // client follows the 303 to /
		t.Fatalf("status = %d, want 200 after redirect", resp.StatusCode)
	}

	ctx := context.Background()
	n, err := st.db.Table[Note]().FindBy(ctx, NoteCols.Title, "A brand new note")
	if err != nil {
		t.Fatalf("find created: %v", err)
	}

	_, body = get(t, c, srv.URL+"/")
	token = csrfToken(t, body)
	resp, err = c.PostForm(srv.URL+"/notes/"+strconv.FormatInt(n.ID, 10)+"/delete", url.Values{"csrf": {token}})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	resp.Body.Close()

	if _, err := st.db.Table[Note]().Find(ctx, n.ID); err == nil {
		t.Fatal("note still exists after delete")
	}
}
