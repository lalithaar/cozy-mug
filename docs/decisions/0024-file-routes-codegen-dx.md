# 0024 — Convention-first DX via build-time codegen (file routes / typed accessors)

- Status: firm (signed off 2026-12-03)
- Date: 2026-12-03
- Supersedes: none (extends 0002/0005/0009/0015/0016; does not reopen them)

## Opinion (spine)

- Not "everyone's best" / not general-purpose. SSR HTML only, with JSON routes if needed.
- Goal: fast time from 0 to a working, safe-enough-to-deploy app on constrained hardware (0015).
- Wiring is done upfront by the compiler (`go/parser` + `go/ast`) and generated Go code — no heavy runtime reflection, no magic globals.
- Core runtime stays stdlib-only (`net/http`, `html/template`, etc.); DB driver remains the sole dep exemption (0001).
- Product/ops modules (roadmap, devlog, analytics, flags, waitlist, maintenance locks, etc.) stay opt-in so unused code is not compiled into lean apps.

## Non-goals / out of scope (restated)

- SPA / decoupled frontend + API-first architectures.
- Real-time / streaming protocols (WebSockets, live multiplayer, complex media/event streaming).
- Distributed microservices / serverless / edge-worker sprawl; target is single-binary on modest/constrained servers.
- Massive multi-tier enterprise / search-heavy scale out of the box.

## DX shape (sketch direction; `examples/app` is the rough reference)

- File-based routes under `routes/` (convention over config). A generate/build step scans source and emits glue into `_dev/` (gitignored); normal `go build` compiles app + generated code. `cozy dev` regenerates on change.
- Handlers are verb-named exports (`Get/Post/Put/Patch/Delete`) with typed params + optional bound form; returns are view structs / redirects. Generated adapters bridge to `core.Handler` (`func(*core.Context) core.Response`).
- Views are convention-mapped (handler/file -> template name) and rendered by returning a view struct; redirects are typed values.
- Data access is request/app-scoped (no `ctx` arg in the ergonomic layer): generated typed accessors capture context.
- JSON routes remain possible when needed (SSR-first, not API-first).

## Identifier conventions (proposed)

- **Model:** singular `PascalCase` struct embedding `data.Model \`db:"<plural_snake>"\`` (e.g. `Note` -> `db:"notes"`). PK `ID`.
- **Fields:** Go `PascalCase`; DB tags `snake_case` (`created_at`). Form/input names default to the db/field snake name. `created_at`/`updated_at`/`version` auto-maintained by convention.
- **DB accessor:** plural `PascalCase` on `db` (generated, request-scoped), e.g. `db.Notes`.
- **Routes (files/URLs):** `routes/` tree, plural resource dirs, lowercase URL-shaped. `index.go` = collection (`/notes`), `[id].go` = member (`/notes/{id}`) -> handler arg `id`; nesting = nesting.
- **Route package name:** one Go package per directory (Go rule). Root `package routes`; `routes/notes/` is `package notes`, etc. Route files are generator input; generated glue lives under `_dev/`.
- **Handlers:** exported `Get`, `Post`, `Put`, `Patch`, `Delete`. Args = typed path params, then optional bound form (`input NoteForm`).
- **View model / form:** `PascalCase` `NoteView`/`HomeView`/`NoteForm` (singular resource + suffix).
- **Templates:** `views/<resource>/<action>.html` (lowercase/snake), e.g. `views/notes/show.html`.
- **Generated view refs:** typed names (generated index), e.g. `views.NotesShow` / `views.HomeIndex` (not stringly-typed).

## Default accessor methods (proposed, request/app-scoped)

- Read: `All() ([]T, error)`, `First() (T, error)`, `Last() (T, error)`, `Find(id any) (T, error)`, `FindOrFail(id any) (T, error)` (404 on miss, maps to `One`/`core.NotFound`), `FindBy(col, v) (T, error)`, `Count() (int64, error)`, `Exists(...) (bool, error)`.
- Query chain: `Where/OrderBy/Limit/With(...)` (existing builder).
- Write: `Create(v *T) error`, `Update(v *T) error`, `Save(v *T) error` (insert when PK zero, else update), `Delete(v *T) error`, `DeleteBy(id any) error`. `Update` keeps whole-row + version-conflict semantics (0016).

## Because

Closes the gap between the current explicit-wiring API and the Rails-like, convention-over-config DX the project is aiming for, while keeping 0001/0015 (stdlib-first, frugal, safe-default) and preserving the existing explicit packages as the compile target.

## Open implementation details (to resolve during build)

- Exact handler signature/return adaptation rules (error returns, ctx access, JSON responses).
- Generated package/layout for `_dev/` and how it integrates with `main`/`go build`.
- `Save`/`FindBy`/`Exists` exact semantics and type of `id`/column args.
- ~~How request scope is constructed and passed (and interaction with transactions).~~
  Resolved 2026-12-10: per-request injected `*data.Scope` built by the generated
  adapter from `db.With(c.R.Context())`; transactions stay `scope.Tx(fn)` inside
  a handler (no cross-handler scope reuse).
- Whether file-based routing coexists with explicit `router.Router` registration (escape hatch).
- Name of the typed view index (`views.NotesShow` vs other).

## Implementation notes

- **Generated dir is `gen/`, not `_dev/`.** The Go tool ignores files/directories
  whose names begin with `_` or `.`, so code emitted under `_dev/` would never be
  compiled or importable. Generated registration glue therefore lives in a
  `gen/` package (gitignored), and `_dev/` stays reserved for future non-Go
  scratch assets. This is the one deviation from the DX sketch above.
- **Request scope primitive** (2026-12-03): `data.Scope` = `db.With(ctx)`, created
  per request from `c.R.Context()`; `ScopedTable[M]`/`ScopedQuery[M]` mirror the
  ctx-taking API with the ctx bound (`FindOrFail(id)`, `All()`, `Create(&v)`,
  `Save(&v)`, `DeleteBy(id)`, `Exists(...)`, `Page(...)`; tx via `scope.Tx(fn)`).
  This is the safe substrate for `db.Notes.*` ergonomics. Open fork: how a route
  handler *obtains* its scope. The sketch's package-global `db` + context-free
  methods implies ambient request state, which Go cannot provide safely (no
  goroutine-local); the two viable options are (a) an explicit injected handler
  parameter (`func Get(db *data.Scope, id int64)`) set by generated wiring, or
  (b) an app-owned global `*data.Scope` built with `context.Background()` that
  drops request cancellation/deadline propagation. Recommend (a); pending human
  call because it sets handler signatures framework-wide.
  **Resolved 2026-12-10 (human sign-off): injected parameter (a).** No ambient
  state. Shape: a handler may declare one param typed `*data.Scope` (convention
  name `db`); the scanner recognises it by type (a path param is matched by name,
  a form input is the remaining param), and the generated adapter builds
  `scope := db.With(c.R.Context())` per request and passes it. That makes the
  generated entry point `func Register(r *router.Router, db *data.DB)`, so the
  app owns the handle (`app.Run`'s `OnDB` gives it out). Option (b) is rejected,
  not deferred: it would silently drop request cancellation and allow one
  request's scope to be reused by another.
- **Handler contract v1** (locked 2026-12-03): path params typed `string/int/int64`
  first, then at most one input param of a local named type bound via `form.Bind`
  (handler receives `.Value`; a view result re-renders as 422 when the form is
  invalid). Returns are a view struct, `(view, error)`, `core.Response`, or
  `(core.Response, error)`; errors go through `c.Error`. View structs embed
  `core.Globals` (filled by `c.Render`). Template mapping: `index.go` GET/POST ->
  `<dir>/index`, `[id].go` GET/POST -> `<dir>/show`, PUT/PATCH -> `<dir>/edit`;
  override with `//cozy:view <name>`. Redirects are `core.Response` (no separate
  typed Redirect in v1); create handlers that must also re-render on validation
  failure are a known gap to revisit (needs a ctx-free render value or a result
  union).
- **Scope parameter is generated** (rev 4, 2026-12-10). The author writes no
  scope parameter: route files are generator input (`//go:build cozygen`) and the
  generator emits a copy of each handler in `routes/<dir>/zz_gen.go` with
  `db *data.Scope` prepended; `gen/routes_gen.go` then calls the copy with
  `scope` first, and `Register(r, store *data.DB)` still panics on a nil handle.
  Chosen over the author writing the parameter (a signature the generator also
  depends on, in files that are not compiled anyway) and over inlining the body
  into the adapter closure in `gen/` (types declared beside the handler would
  stop resolving). Two rev 3 objections were wrong and are withdrawn: "the
  authored file is not compiled" only means the build tag excludes it, not that
  anything errors; and "the generated package must exist before the route
  packages compile" is the ordering every generator has, which the custom
  compile step already provides.
- **Scope injection is an inlined closure local** (rev 5, 2026-12-10; supersedes
  the rev 4 note above). The author declares no scope parameter: route files are
  generator input (`//go:build cozygen`) and `cozy` re-emits each handler body
  inside the adapter, where it declares `db := appDB.With(c.R.Context())` and
  calls no other function. The body appears once; nothing is generated in the
  route tree; `Register(r *router.Router, appDB *data.DB)` panics on a nil handle.
  Rev 4 recorded a generated copy per route dir (`zz_gen.go`); that was my
  mis-record, not a decision, and is withdrawn. Open item that the inlined form
  creates: a type declared in the route package (`NoteView`, `NoteForm`) cannot be
  named from `gen/`, so those types must move to a compiled package or be
  generated with the route (design doc 13.1).
- **Scope adapter is generated per route directory** (2026-12-10, built). With the
  inlined-closure shape, the adapter has to sit in the route package or the
  handler's types cannot resolve, so `cozy routes --gen` now writes
  `routes/<dir>/zz_gen.go` (package of that dir, `Register(r, appDB)` holding the
  closures) and a thin `gen/routes_gen.go` that calls each directory in import-path
  order and panics on a nil handle. Consequences: a file with no verb handler is
  not generator input (no tag, compiled normally) and holds the view/form types; a
  file with a verb handler must carry `//go:build cozygen`; the scanner skips its
  own `zz_gen.go`. Blocker found while compiling a real app: Go rejects `[id].go`
  as an input file name and `[id]/` as an import path, so brackets cannot appear in
  any path that compiles. Member-route naming needs a new shape; design doc 13.2
  lists the options and nothing is decided.
- **Member route files are named after their param** (2026-12-10, built;
  supersedes `[id].go`). Go rejects a bracketed file name ("invalid input file
  name") and a bracketed directory ("invalid char '['" in the import path), and
  the adapter now lives in the route directory, so that directory must compile.
  Rule: `index.go` is the collection at its directory; any other file is a member
  whose name is the path param, so `routes/notes/id.go` serves `/notes/{id}`.
  Directory segments stay literal, so a param comes only from a member file and
  `/notes/{id}/comments` has no shape yet. Rejected: `_id.go` (the go tool ignores
  leading-underscore files, and a marker adds nothing the name does not say).
