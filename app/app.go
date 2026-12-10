// Package app assembles a cozy-mug application (ADR 0009).
//
// It wires the pieces in the correct order — Logger (outermost) -> Errors ->
// Session -> Processors -> Views -> CSRF -> Router — mounts static assets, and
// exposes the result as an http.Handler. Apps never hand-wire middleware order;
// the ordering knowledge lives here.
package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lalithaar/cozy-mug/core"
	"github.com/lalithaar/cozy-mug/data"
	"github.com/lalithaar/cozy-mug/flash"
	"github.com/lalithaar/cozy-mug/funcs"
	"github.com/lalithaar/cozy-mug/router"
	"github.com/lalithaar/cozy-mug/session"
	"github.com/lalithaar/cozy-mug/settings"
	"github.com/lalithaar/cozy-mug/ui"
	"github.com/lalithaar/cozy-mug/upload"
	"github.com/lalithaar/cozy-mug/views"
)

// Config assembles an App.
type Config struct {
	// Assets is an fs.FS containing the app's "views/" directory (see 0006) and,
	// optionally, a "static/" directory. Usually //go:embed views static.
	Assets fs.FS

	// DB is the database connection opened at boot (main opens it and passes it
	// here). Required when AutoMigrate is set; otherwise the app's store holds
	// its own db reference.
	DB *data.DB

	// Routes registers the app's routes. Routing lives in the router package;
	// this is the route table (e.g. a handlers.Register function). May be nil.
	Routes func(*router.Router)

	// Dev enables verbose error pages (see 0007).
	Dev bool

	// Logger receives the request log. nil uses slog.Default().
	Logger *slog.Logger

	// UI includes the default ui component library: its template funcs are
	// merged and its stylesheet is mounted at /static/ui/.
	UI bool

	// Funcs are the app's own template funcs (optional).
	Funcs template.FuncMap

	// Session enables sessions and CSRF protection (0013). nil disables both.
	// The default is session.NewStore(db) (server-side, revocable); session.New
	// seals sessions into the cookie instead. The example wires it here.
	Session *session.Store

	// Flash, when true and Session is configured, automatically appends
	// flash.Processor() to Processors so queued one-shot messages are exposed
	// to every view as {{.Values.flash}} and consumed on first render (0020).
	// Opt-in: apps that don't use flash can leave it false.
	Flash bool

	// Processors compute request-scoped values (current user, flash) exposed to
	// every view as {{.Values.name}} (gap 7). They run after sessions and before
	// views, so a processor may read the session. Optional.
	Processors []core.Processor

	// Uploads, if set, is mounted as a file server at store.Prefix (default
	// /uploads/) so stored upload keys are publicly addressable. The same
	// instance should be handed to handlers for Save/Open. Optional.
	// It must implement upload.PublicStore.
	Uploads upload.PublicStore

	// Models, when AutoMigrate is set, are the model values (pointers to
	// structs embedding data.Model) whose schema is applied on boot. Optional.
	Models []any

	// AutoMigrate, when true and Dev is true, applies model-derived DDL
	// (data.SchemaSQLFor) on boot before routes are registered. It is a
	// development convenience only: app.New errors if AutoMigrate is set
	// without Dev. Production always uses cozy migrate (0016, superseded in
	// part by 0023).
	AutoMigrate bool
}

// App is an assembled application. It is an http.Handler, so tests and the agent
// CLI drive it in-process via ServeHTTP.
type App struct {
	cfg    Config
	router *router.Router
	views  *views.Set
}

// New assembles an App from cfg.
func New(cfg Config) (*App, error) {
	if cfg.Assets == nil {
		return nil, errors.New("app: Config.Assets is required (embed the views/ directory)")
	}
	viewFS, err := fs.Sub(cfg.Assets, "views")
	if err != nil {
		return nil, fmt.Errorf("app: no views/ directory in Assets: %w", err)
	}

	funcs := template.FuncMap{}
	for name, fn := range cfg.Funcs {
		funcs[name] = fn
	}
	if cfg.UI {
		for name, fn := range ui.Funcs() {
			funcs[name] = fn
		}
	}
	set, err := views.New(viewFS, funcs)
	if err != nil {
		return nil, err
	}

	r := router.New()
	opts := core.Options{Dev: cfg.Dev, Logger: cfg.Logger}
	r.Use(core.Logger(opts))
	if cfg.Dev {
		r.Use(devInjectMiddleware)
	}
	r.Use(core.Errors(opts))

	// Dev-only auto-schema (0023): apply model-derived DDL on boot so `cozy
	// dev` and tests don't need manual SchemaSQL() exec. Production never
	// takes this path — app.New errors if AutoMigrate is set without Dev.
	if cfg.AutoMigrate && !cfg.Dev {
		return nil, errors.New("app: AutoMigrate requires Dev (production schema comes from cozy migrate)")
	}
	if cfg.AutoMigrate {
		if cfg.DB == nil {
			return nil, errors.New("app: AutoMigrate requires Config.DB")
		}
		for _, m := range cfg.Models {
			stmts, err := data.SchemaSQLFor(cfg.DB, m)
			if err != nil {
				return nil, fmt.Errorf("app: automigrate schema for %T: %w", m, err)
			}
			for _, s := range stmts {
				if _, err := cfg.DB.ExecContext(context.Background(), s); err != nil {
					return nil, fmt.Errorf("app: automigrate exec: %w", err)
				}
			}
		}
	}
	if cfg.Session != nil {
		r.Use(cfg.Session.Middleware)
	}
	if len(cfg.Processors) > 0 {
		r.Use(core.Processors(cfg.Processors...))
	}
	// Flash, when enabled with sessions, pops one-shot messages from the
	// session and exposes them as {{.Values.flash}} on every view. It runs
	// with the other processors, after sessions and before views (0020).
	if cfg.Flash && cfg.Session != nil {
		r.Use(core.Processors(flash.Processor()))
	}
	// Views before CSRF: a rejected unsafe request still renders its error page
	// with the global values. Views installs the renderer, it does not dispatch.
	r.Use(views.Middleware(set))
	if cfg.Session != nil {
		r.Use(cfg.Session.CSRFMiddleware)
	}

	if cfg.UI {
		r.StaticFS("/static/ui/", ui.FS())
	}
	if staticFS, err := fs.Sub(cfg.Assets, "static"); err == nil {
		r.StaticFS("/static/", staticFS)
	}
	if cfg.Uploads != nil {
		prefix := cfg.Uploads.StoragePrefix()
		if prefix == "" {
			prefix = "/uploads/"
		}
		r.Mount(prefix, cfg.Uploads.Handler())
	}
	if cfg.Dev {
		r.Mount("/__cozy/", devReloadHandler{})
	}
	if cfg.Routes != nil {
		cfg.Routes(r)
	}

	return &App{cfg: cfg, router: r, views: set}, nil
}

// Must is New, panicking on error. Boot-only (see 0007).
func Must(cfg Config) *App {
	a, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return a
}

// Router exposes the underlying router as an escape hatch (e.g. to add routes
// after assembly).
func (a *App) Router() *router.Router { return a.router }

// ServeHTTP dispatches the request through the assembled router.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.router.ServeHTTP(w, r) }

// ListenAndServe serves the app on addr with production-safe defaults: read and
// header timeouts, a write deadline, an idle timeout, and graceful shutdown on
// SIGINT/SIGTERM. Calling this blocks until the server stops.
func (a *App) ListenAndServe(addr string) error {
	srv := a.server(addr)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	err := <-errCh
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// RunConfig is the convenience boot config (ADR 0024 direction). It maps the
// common case to settings + data.Open + session + app assembly. For full
// control use Config + New/Must.
type RunConfig struct {
	Assets  fs.FS
	DB      string // DSN/path; defaults to DATABASE_URL or app.db
	Port    string // defaults to PORT or 8080
	Dev     *bool  // defaults to DEV/APP_ENV
	UI      bool
	Funcs   template.FuncMap
	Session *session.Store // nil => DB-backed session store
	Models  []any
	// OnDB, if set, receives the opened handle before routes register, so
	// handlers can close over it (the store pattern). Seed runs after this.
	OnDB    func(*data.DB)
	Seed    func(context.Context, *data.DB) error
	Timeout time.Duration
	Routes  func(*router.Router)
}

// DefaultFuncs returns the default template function set.
func DefaultFuncs() template.FuncMap { return funcs.Funcs() }

// CookieSession builds a cookie-backed session store from a raw key string. The
// key is hashed to 32 bytes with SHA-256, so any passphrase works; use a stable,
// high-entropy secret from env/config in production.
func CookieSession(key string) *session.Store {
	sum := sha256.Sum256([]byte(key))
	s, err := session.New(session.Options{Key: sum[:]})
	if err != nil {
		panic(err)
	}
	return s
}

// Run boots and serves an app using environment defaults where values are unset.
// It owns the DB connection.
func Run(cfg RunConfig) error {
	env := settings.Load()
	dsn := cfg.DB
	if dsn == "" {
		dsn = env.DatabaseURL
	}
	dev := env.Dev
	if cfg.Dev != nil {
		dev = *cfg.Dev
	}
	port := cfg.Port
	if port == "" {
		port = env.Port
	}
	port = strings.TrimPrefix(port, ":")
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	ctx := context.Background()
	db, err := data.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.OnDB != nil {
		cfg.OnDB(db)
	}

	sess := cfg.Session
	if sess == nil {
		sess, err = session.NewStore(db, session.Options{})
		if err != nil {
			return err
		}
		if err := sess.EnsureSchema(ctx); err != nil {
			return err
		}
	}

	fn := cfg.Funcs
	if fn == nil {
		fn = DefaultFuncs()
	}

	a, err := New(Config{
		Assets:      cfg.Assets,
		DB:          db,
		Routes:      cfg.Routes,
		Dev:         dev,
		UI:          cfg.UI,
		Funcs:       fn,
		Session:     sess,
		Flash:       true,
		Models:      cfg.Models,
		AutoMigrate: dev,
	})
	if err != nil {
		return err
	}

	if cfg.Seed != nil {
		if err := cfg.Seed(ctx, db); err != nil {
			return err
		}
	}

	srv := a.Server(":" + port)
	srv.ReadTimeout = timeout
	srv.WriteTimeout = timeout + 30*time.Second
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	case <-sigCtx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	err = <-errCh
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// Server returns the *http.Server behind ListenAndServe so an app can tune
// timeouts or call Shutdown itself. ServeHTTP still dispatches through the
// assembled router.
func (a *App) Server(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           a,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func (a *App) server(addr string) *http.Server { return a.Server(addr) }
