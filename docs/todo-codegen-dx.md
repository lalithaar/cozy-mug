# TODO — Bridge current framework (A) to convention DX (B)

Source of truth for direction: `docs/decisions/0024-file-routes-codegen-dx.md` (firm, 2026-12-03). Scope-injection slice: `docs/specs/20261210-prd-scope-injection.md` + `docs/specs/20261210-design-scope-injection.md`. Live example: `examples/notes_app/`. Current reality: explicit wiring in `app/`, `core/`, `router/`, `data/`, `views/`, `form/`, `flash/`, `cmd/cozy/`.

## A (current) -> B (target)

- **Boot:** `app.Must(app.New(app.Config{Assets,DB,Routes,Session,Processors,...}))` + manual `ListenAndServe` -> `app.Run(app.Config{Assets,DB:"postgres://..."|dsn,Port,Dev,Session,Seed,Timeout,UI,Funcs,...})` with settings defaults.
- **Routing:** explicit `router.Router` registrations (`router/router.go`) -> file-based `routes/` scanned by convention; generated registration.
- **Handlers:** `func(*core.Context) core.Response` (`core/handler.go`) -> exported `Get/Post/Put/Patch/Delete` with typed path params + optional bound form; return view struct / redirect value.
- **Views:** `c.Render(status,"name",&View{})` with string names (`core/context.go`,`views/views.go`) -> convention-mapped template name + typed view index (`views.*`); auto-render returned view values.
- **Data:** `db.Table[M]().Where(C[M]("id").Eq(id)).One(ctx)` / ctx-based CRUD (`data/table.go`,`data/mutate.go`) -> request/app-scoped generated accessors (`db.Notes.Find(id)`, `All()`, `Create(&v)`, no ctx arg). Spec: `docs/specs/20261211-prd-db-accessor.md`.
- **Flash:** `flash.Add(c,...)` / `flash.Messages` / processor (`flash/flash.go`) -> ergonomic `flash.Set/Pop` style that works in handler flow (request-scoped).
- **Build:** hand-wired Go only -> build-time generate (`go/parser`+`go/ast`) emitting `_dev/` (gitignored), compiled with app; `cozy dev` regenerates on change.

## 1. Boot / app API (`app/`)
- [x] Add `app.Run(cfg RunConfig) error`: loads `settings`, opens DB (`data.Open`), builds default DB session (`session.NewStore` + `EnsureSchema`), wires `Logger->Errors->Session->Processors->Views->CSRF->Router`, mounts static/ui/uploads, applies dev auto-migrate when enabled, runs `Seed`, serves with timeouts/shutdown. (`app/app.go`, 2026-12-03)
- [x] Support DSN-string DB config (`RunConfig.DB`) alongside explicit `*data.DB` (`Config.DB`).
- [x] Add `app.DefaultFuncs()` (bundle `funcs.Funcs()`) and `app.CookieSession(key)` (cookie store, SHA-256-derived key).
- [x] Add run defaults: `Port`, `Dev`, `Seed`, `Timeout`, and `OnDB func(*data.DB)` (hand the opened handle to a store before routes register).
- [x] Keep explicit `New/Must/Config/ListenAndServe` working (escape hatch / current API).

## 2. File-route scanner (`cmd/cozy` generate / internal generator)
- [x] Implement `routes/` walker: map `routes/index.go` -> `/`, `routes/notes/index.go` -> `/notes`, `routes/notes/[id].go` -> `/notes/{id}`, nested dirs nest; reject invalid shapes with clear errors. (`internal/routegen`, 2026-12-03)
- [x] Parse Go source with `go/parser`/`go/ast` (no heavy reflection): collect exported verb funcs (`Get/Post/Put/Patch/Delete`), params (name/type, incl. `[id]`), optional form input param, return types.
- [x] Enforce/assume one package per dir (Go rule) and the naming conventions from ADR 0024; document the "route files are generator input" constraint (sketch shows repeated `package routes`, which is invalid across dirs — route input files carry a `cozygen` build tag).
- [x] Add `cozy routes [DIR]` dry-run: scans and prints the method/pattern/file table (e.g. `GET /notes/{id} notes/[id].go`). Verified against `examples/notes_app/routes`.
- [x] Emit generated glue: `cozy routes --gen` writes `gen/routes_gen.go` (package `cozygen`, func `Register(*router.Router)`) with per-route adapters, gofmt'd; deterministic, safe to delete/regenerate. (`internal/routegen/emit.go`, 2026-12-03)
- [ ] Wire generator into `cozy dev` (regenerate on change) and a `go build`/`go:generate` step so normal builds pick it up.

## 3. Handler adapters / runtime
- [x] Generate adapters from scanned signatures to `core.Handler` (`func(*core.Context) core.Response`). (`internal/routegen/emit.go`, v1 contract in ADR 0024)
- [x] Path param extraction + type coercion from `c.Param` (`int64/int/string`); invalid path value -> `core.NotFound`. 
- [x] Form binding: one input param -> `form.Bind[T](c)`; handler receives `.Value`; view results render 422 when the form is invalid.
- [x] Return handling: `View`/`(View,error)` auto-render; `core.Response`/`(Response,error)` passthrough; errors via `c.Error`. (Typed Redirect deferred; redirect = `core.Response`.)
- [x] Define request-scope injection for handlers that need context/services (db/flash/session/current user) without magic globals; prefer explicit generated wiring. Decided 2026-12-10: one injected `*data.Scope` param, no ambient state (see ADR 0024). Emitter support still open.
- [ ] Create-handler "redirect on success / re-render on invalid" in one signature (needs ctx-free render value or result union; see ADR note).
- [ ] Keep explicit router registration as escape hatch (coexistence decision per ADR 0024).

## 4. View convention / typed view index
- [ ] Define convention mapping (route + verb -> template name, e.g. notes/index Get -> `views/notes/index.html`, `[id]` Get -> `views/notes/show.html`) and allow override.
- [ ] Generate typed view refs (`views.HomeIndex` / `views.NotesShow` style; final name per ADR open item) so handlers can return/target views without stringly-typed names.
- [ ] Implement auto-render for returned view structs (set status, resolve template, inject `core.Globals`/Values).
- [ ] Confirm layout/block conventions remain `views` package-compatible (`views.New`/`Render`).

## 5. Data ergonomic layer (generated, request/app-scoped)
- [x] Primitive: `data.Scope` (`db.With(ctx)`) binds the request context once; `ScopedTable[M]`/`ScopedQuery[M]` mirror the ctx-taking API without a `ctx` arg (`FindOrFail`, `All`, `Create`, `Save`, `DeleteBy`, `Exists`, `Page`, ...). Tests cover CRUD, Tx, and ctx cancellation. (`data/scope.go`, 2026-12-03)
- [x] Decide how a route handler obtains its `*data.Scope` (ADR 0024 Implementation notes): explicit injected handler param (`func Get(db *data.Scope, id int64)`), generated `Register(r, db)` builds it per request; app-owned global rejected. (2026-12-10)
- [x] Generate typed table accessors from model/DB declarations (`db.Notes`, named from the `db:` table tag) that capture the scope (no `ctx` arg in ergonomic methods). (`gen/appdb/db_gen.go`, `cozy generate db`; `docs/specs/20261211-design-db-accessor.md`, 2026-12-11)
- [x] Core convenience methods over `data.Table[M]` (context-based): `Find`, `FindOrFail` (404 on miss), `FindBy`, `First`, `Last`, `Exists`, `Save` (insert when PK zero else update), `DeleteBy`. (`data/convenience.go`, 2026-12-03)
- [x] Implement default request-scoped methods via `data.Scope` + `ScopedTable`/`ScopedQuery`: `All`, `First`, `Last`, `Find`, `FindOrFail`, `FindBy`, `Count`, `Exists`, `Where/OrderBy/Limit/Offset/With` passthrough, `Create`, `Update`, `Save`, `Delete`, `DeleteBy`, `Page`.
- [ ] Define `Save`/`FindBy`/`Exists`/`id`-arg semantics precisely (open ADR item); keep `Update` whole-row + version-conflict behavior (`0016`).
- [x] Generate/standardize column tokens (`C[M]`/`R[M]`) or typed field helpers so queries stay checked. `cozy generate model` and `cozy new` emit the `C[M]` token blocks; further token polish stays a separate slice.
- [ ] Emit the token struct with the model, one token per column and per relation, so a query reads exactly `posts, err := db.Posts.With(P.Author).Where(P.AuthorID.Eq(uid)).OrderBy(P.CreatedAt.Desc()).Limit(10).All()`. Today `NoteCols` is hand-written and partial (it can miss a column) and a relation is the string `data.R[Post]("Author")`; a rename does not fix either. Then the snippet in `docs/decisions/0016` and `README.md` is real code, and call sites get shorter than the old `db.Table[Post]()` form. (Raised by the human 2026-12-11.)
- [x] Decide how scoped accessor obtains `context.Context`/tx: the scope captures `c.R.Context()` once; Tx is `scope.Tx(func(*Tx) error)`. (Injection point into handlers still open, above.)

## 6. Flash / form / small ergonomics
- [ ] Add request-scoped flash helpers matching sketch (`Set`/`Pop` or equivalent) built on `session`/`flash.Processor` (no package-global mutable state).
- [ ] Provide `Redirect(...)` return/helper usable from generated handlers (maps to `core.Redirect` / 303-after-POST convention).
- [ ] Confirm form input naming aligns with snake_case/db tags and generated route forms (`NoteForm`).

## 7. CLI / dev integration
- [ ] Make `cozy dev` run the generate step before build and on watched changes; keep existing dev-reload behavior.
- [x] Wire `cozy generate` dispatch from `main.go` and fix its output: `package models` (not `handlers`), real `data.C[M]` token block, no duplicate model in the handler stub, `MkdirAll` before writing `handlers/`. (2026-12-03)
- [x] Add `cozy routes [DIR]` (read-only scan + table) as the first user-facing file-route command. (2026-12-03)
- [ ] Add `cozy new` template(s) that match the new DX once generator exists (or keep current template as explicit mode).

## 8. Compatibility / migration
- [ ] Keep current explicit packages (`core/router/data/views/form/flash/app.New`) as the stable compile target; generated DX is a layer over them.
- [x] Add a reference app (`examples/notes_app`) that boots via `app.Run`, exercises `OnDB`/`Seed`/`Models`, and uses the `data` convenience methods (`FindOrFail`, `Save`, `DeleteBy`, `FindBy`), `form`, and `flash`. It is part of the root module so `go test ./...` covers it; grow it as each DX step lands. (2026-12-03) Now on file routes and
the generated `db.Notes` handle: model in `models/`, no hand-wired store.
(2026-12-11)
- [ ] Provide a migration path for docs/manual from explicit wiring to convention DX. (`examples/app` was the rough sketch; it was deleted on 2026-12-11 after `examples/notes_app` took over the shape.)
- [x] Update README to match the real shipped DX. `examples/notes_app` is the live example: file routes, generated handle, generated registration. (2026-12-11)

## 9. Verification
- [x] Unit tests: signature adaptation (`emit`), path coercion, view/response returns, `//cozy:view` override, DELETE-requires-response, second-return validation, ≤1 input. (`internal/routegen`, 2026-12-03)
- [ ] Unit tests: generated accessor methods (incl. `FindOrFail` 404, `Save`, version conflict).
- [ ] Integration test: generated example app boots, serves routes, renders views, creates/finds records, flash across redirect.
- [x] `examples/notes_app` tests cover index/show/404/CSRF-reject/create+delete over the real middleware stack; smoke-booted via `app.Run` (200 + seeded row). (2026-12-03)
- [ ] `go test ./...` (+ race/vet as used by CI) green; `cozy dev` rebuild/regenerate loop covered.
- [x] A fresh clone builds with one command: `//go:generate` in the app's `main.go` runs `cozy routes --gen routes`, so `go generate ./...` writes `gen/` before the first build; CI runs it before vet/test/build; README documents it. The copy drops `//go:generate` lines, so a second run cannot nest `gen/app/gen`. (2026-12-11)

## Open details (resolve during implementation; see ADR 0024)
- [ ] Handler signature/return adaptation rules (error returns, ctx access, JSON responses).
- [ ] Generated package/layout under `_dev/` and how `main`/`go build` composes it.
- [ ] Exact `Save`/`FindBy`/`Exists`/`id` arg semantics.
- [ ] Request-scope construction + transaction interaction.
- [ ] File-based routing coexistence with explicit `router.Router`.
- [ ] Typed view index naming (`views.NotesShow` vs alternative).
