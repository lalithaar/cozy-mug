# Design — Scope injection into file-route handlers

- Status: draft, for review before implementation
- Date: 2026-12-10
- Related: ADR 0024, `docs/specs/prd-scope-injection.md`
- Code today: `internal/routegen/routegen.go` (scanner), `internal/routegen/emit.go`
  (emitter), `data/scope.go`, `cmd/cozy/routes.go`

## 1. Context and scope

ADR 0024 makes file routes the convention and generates the wiring. The scope
fork is closed: a handler that needs data declares one `*data.Scope` parameter and
the generated adapter builds it per request from the app's `*data.DB`.

This doc fixes the rules: how a parameter is classified, what the generator
emits, every edge case and its outcome, the error text, and the test plan. It
covers this slice only.

## 2. Goals and non-goals

**Goals**

- One rule for reading a handler signature, shared by scanner and emitter.
- Generated glue that is obvious, deterministic, and gofmt-clean.
- Explicit, testable behavior for every ambiguous signature.

**Non-goals**

- Injecting any other framework value (session, flash, user, logger, config).
- Changing the data layer. `data.Scope` already exists and is tested.
- Migrating `examples/app`, which does not build and is a separate task.
- Any runtime reflection, container, or DI library.

## 3. Decision summary

1. A handler may declare **at most one** parameter of type `*data.Scope`.
2. It is recognised **by type**, not by name or position.
3. Path parameters are still matched **by name**. They win over everything else.
4. The single remaining parameter is the form input (`form.Bind`), as today.
5. The generated entry point becomes `Register(r *router.Router, db *data.DB)`.
6. Each adapter that needs a scope starts with
   `scope := db.With(c.R.Context())` and passes `scope` in that argument slot.
7. `Register` panics at boot if `db == nil` **and** at least one route needs a
   scope. If no route needs one, `nil` is accepted.

Why free position instead of "scope first": the generated call is positional, so
position is already known to the generator; forcing an order would add a rule
with no benefit and would break `func Get(id int64, db *data.Scope)` which reads
naturally for member routes.

## 4. API surface

Route file (the author's code):

```go
// routes/notes/[id].go
package notes

func Get(db *data.Scope, id int64) NoteView {
	n, err := db.Table[Note]().FindOrFail(id)
	...
}
```

Generated glue (`gen/routes_gen.go`):

```go
func Register(r *router.Router, db *data.DB) {
	r.Get("/notes/{id}", func(c *core.Context) core.Response {
		idArg, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			return c.Error(core.NotFound(err))
		}
		scope := db.With(c.R.Context())
		v := n0.Get(scope, idArg)
		return c.Render(http.StatusOK, "notes/show", &v)
	})
}
```

App call site:

```go
app.Run(app.RunConfig{
	...
	Routes: func(r *router.Router) { cozygen.Register(r, notesDB) },
})
```

`app.Config.Routes` stays `func(*router.Router)`. The one-line closure keeps the
framework API unchanged; adding a second `RoutesDB` field would be a bigger
public surface for no gain.

## 5. Scanner rules

Walk each handler parameter in declaration order and assign exactly one role:

| Step | Condition | Role |
|---|---|---|
| 1 | name equals a `{param}` in the route pattern | path param; type must be `string`, `int`, or `int64` |
| 2 | type resolves to `*data.Scope` (the cozy `data` package) | scope |
| 3 | anything else | candidate form input |

After the walk: more than one scope → error; more than one form candidate →
error (this is today's "at most one input param" rule, kept).

Type resolution for step 2 uses the file's imports, not the bare text, so an alias
works:

```go
import d "github.com/lalithaar/cozy-mug/data"
func Get(db *d.Scope) NoteView
```

`data.Scope` (value) and `*otherpkg.Scope` are **not** scope parameters. The value
form is rejected with a dedicated error instead of being silently treated as a
form input, because the failure would otherwise be confusing at `form.Bind`.

## 6. Edge cases and outcomes

| # | Signature / situation | Outcome |
|---|---|---|
| E1 | `Get(db *data.Scope) HomeView` | scope only; passes `scope` |
| E2 | `Get(db *data.Scope, id int64)` | scope + path param |
| E3 | `Post(db *data.Scope, input NoteForm)` | scope + form; 422 on invalid form |
| E4 | `Get(id int64, db *data.Scope)` | allowed; position is free |
| E5 | `Get(a, b *data.Scope)` | **error**: at most one scope |
| E6 | `Get(db data.Scope)` | **error**: scope must be `*data.Scope` |
| E7 | `Get(db *d.Scope)` with `d` = the cozy `data` import | allowed (alias) |
| E8 | `Get(db *dbpkg.Scope)` where `dbpkg` is a different package | **error**: not an input, name `db` looks like scope — message names the expected type |
| E9 | route `[db].go` and `Get(db *data.Scope)` | **error**: path param `db` is missing (declared as scope) |
| E10 | route `[id].go` and `Get(id string)` | unchanged: path params are typed `string/int/int64` |
| E11 | `Get(*data.Scope)` (unnamed param) | allowed; passed positionally, named scope variable in glue is `scope` |
| E12 | two handlers in one file, one with scope, one without | allowed; only the first gets the `scope :=` line |
| E13 | no route in the app takes a scope | `Register(r, db)` still takes `db`; no `data` import emitted; `nil` accepted |
| E14 | `Register(r, nil)` and a route needs scope | **panic at boot** with a message naming the route (per `0007`, boot-only failure) |
| E15 | handler also needs `*core.Context` | **not supported** in this slice; keep that route on explicit `router` registration (escape hatch) |
| E16 | `DELETE` handler with scope | unchanged: must return `core.Response` or set `//cozy:view` |
| E17 | handler with scope and 2 returns `(NoteView, error)` | unchanged: error goes through `c.Error` |
| E18 | scope param plus a second non-path param | **error**: at most one input param (existing rule, message unchanged) |
| E19 | route files still carrying `//go:build cozygen` | the glue imports those packages, so they must build; the tag must be deleted when a dir is migrated. The scanner parses source and cannot see build tags, so this stays a documented migration step, not a generator error. |
| E20 | nested route dir (`routes/notes/[id]/edit.go`) | same rules; each package imports `data` itself |
| E21 | request cancelled mid-handler | data call returns the ctx error; existing `c.Error` path. No change. |
| E22 | handler starts `scope.Tx(...)` | supported: `Tx` uses the bound ctx. Do not create a second scope inside the tx. |
| E23 | two requests in parallel | separate scopes, separate contexts; no shared mutable state in glue |
| E24 | regenerate twice | byte-identical (golden test) |
| E25 | route dir without scope routes | glue for that dir unchanged |

## 7. Error messages

Follow the existing `routegen: <file>: <func>: …` shape:

- `routegen: routes/notes/index.go: Post: at most one scope parameter (*data.Scope), got 2`
- `routegen: routes/notes/index.go: Post: scope parameter must be *data.Scope, got data.Scope`
- `routegen: routes/notes/index.go: Post: parameter "db" has type *otherpkg.Scope; expected *data.Scope`
- `routegen: routes/notes/[db].go: Get: path parameter "db" is declared as *data.Scope`
- `routegen: routes/notes/index.go: Post: at most one input param is supported, got 2`

## 8. Generation lifecycle

`cozy routes --gen` writes `gen/routes_gen.go` (gitignored). `gen/` is a normal
package, so normal `go build` compiles it once it exists; a fresh clone needs one
generation step before it builds. Wiring generation into `cozy dev` and a
`go:generate` line is item 2 of the todo list and stays out of this slice.

Route files themselves are ordinary Go files that must build, because the glue
imports them. The `cozygen` build tag was a temporary guard for the sketch target
(`examples/app`, `examples/notes_app/routes` as first drafted); migrating a dir
means deleting the tag.

## 9. Alternatives considered

- **Ambient package global.** `db` as a `var` with `context.Background()`.
  Rejected: loses cancellation, invites cross-request reuse, and cannot be
  isolated in tests.
- **Goroutine-local scope.** Not available in Go without `unsafe` hacks.
  Rejected.
- **`(c *core.Context, db *data.Scope)` dual parameter.** Rejected: pulls the
  framework type back into every handler, which is the thing being removed.
- **Scope injected only when the first parameter is named `db`.** Rejected: name
  is cosmetic, and a path param may legitimately be named `db`.
- **`app.Config.RoutesDB func(*router.Router, *data.DB)`.** Rejected for now: one
  closure line is cheaper than a second public field.

## 10. Cross-cutting concerns

- **Security.** The scope is derived from the request context, so per-request
  authorization checks written inside a handler apply. No global handle means a
  handler cannot read another request's identity by accident.
- **Concurrency.** One scope per request, created inside the adapter; nothing in
  the glue is shared mutable state.
- **Observability.** Request id and logging stay on `core.Context`; they are not
  injected in this slice.
- **Performance.** One small allocation per scope-taking request; no reflection.
- **Frugality.** Zero new dependencies; `go/parser`/`go/ast` already used.

## 11. Test plan

1. **Scanner table tests.** One case per row in section 6 that the scanner can
   see (E1-E11, E18): expected role per param and expected error text.
2. **Emitter tests.** Golden output for: scope only, scope + path, scope + form,
   scope after path, no-scope regression, nil-db panic branch, import pruning.
3. **Determinism.** Emit twice, compare bytes (E24).
4. **Integration.** Migrate `examples/notes_app`: delete the `cozygen` tags,
   generate glue, boot through `app.Run` with `Routes: func(r){ cozygen.Register(r, db) }`,
   keep the existing index/show/404/CSRF/create-delete tests green.
5. **Repo gates.** `go build ./...`, `go vet ./...`, `gofmt -l`, `go test ./...`.

## 12. Migration and compatibility

- Generated `Register` changes signature: `Register(r)` → `Register(r, *data.DB)`.
  Only generated call sites exist, so no app code breaks outside the examples.
- Handlers without a scope parameter are untouched (R7).
- `examples/app` stays out of scope; it does not build.

## 13. Open questions for review

1. Is the free-position rule acceptable, or should the scope always be first?
2. Should E8 (a `*something.Scope` param named `db`) be an error or just a form
   input? This doc says error, to avoid a confusing `form.Bind` failure.
3. Should `Register` take the scope factory instead (`func(context.Context) *data.Scope`)
   so the app can decide scope construction? This doc says no — one obvious path,
   and `db.With` is already the factory.
