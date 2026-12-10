# Design — Scope injection into file-route handlers

- Status: draft, for review before implementation
- Date: 2026-12-10 (rev 2: fixed-prefix, mandatory scope)
- Related: ADR 0024, `docs/specs/prd-scope-injection.md`
- Code today: `internal/routegen/routegen.go` (scanner), `internal/routegen/emit.go`
  (emitter), `data/scope.go`, `cmd/cozy/routes.go`

## 1. Context and scope

ADR 0024 makes file routes the convention and generates the wiring. The scope
fork is closed: a handler that needs data declares `db *data.Scope` and the
generated adapter builds it per request from the app's `*data.DB`.

This doc fixes the rules: the handler shape, what the generator emits, every
edge case and its outcome, the error text, and the test plan. It covers this
slice only. The framework is internal, so signatures may change freely; backward
compatibility is not a constraint.

## 2. Goals and non-goals

**Goals**

- One handler shape, readable at a glance, with no ambiguity to resolve.
- Generated glue that is obvious, deterministic, gofmt-clean, and type-checked by
  the compiler rather than by the scanner.
- Explicit, testable behavior for every wrong signature.

**Non-goals**

- Injecting any other framework value (session, flash, user, logger, config), or
  a `*core.Context` parameter.
- Per-model accessors (`db.Notes.All()`). Separate decision, see section 13.
- Changing the data layer. `data.Scope` exists and is tested.
- Migrating `examples/app`, which does not build and is a separate task.
- Any runtime reflection, container, or DI library.

## 3. Decision summary

1. The **first parameter of every route handler is `db *data.Scope`**. Always
   present, always first, never optional.
2. It is found by **position**. The scanner checks the declared type only to give
   a readable error instead of a compile error inside `gen/`.
3. Path parameters follow, matched **by name** against `{param}`, as today.
4. The single remaining parameter is the form input (`form.Bind`), as today.
5. The generated entry point is `Register(r *router.Router, db *data.DB)`.
6. Every adapter starts with `scope := db.With(c.R.Context())` and passes
   `scope` as the first argument.
7. `Register` panics at boot when `db == nil`. Every route needs it, so there is
   no partial case.
8. A route that uses no data still declares `db` and leaves it unused. Go allows
   unused parameters, so this costs one word and no warning.
9. Position 1 is reserved for a future `*core.Context` slot, so the prefix can
   grow without renumbering anything.

Why position instead of type: the earlier draft found `*data.Scope` by type, in
any position. That needed import resolution, a second classification rule, and
six error cases (two scopes, wrong package, value form, shadowing, ordering), all
to allow omitting one word. Position needs none of that, and every signature then
has one shape.

Why not let the generator write the parameter: see section 9, "generator inserts
the parameter".

## 4. API surface

Route file (the author's code):

```go
// routes/notes/[id].go
package notes

func Get(db *data.Scope, id int64) NoteView {
	n, err := db.Table[Note]().FindOrFail(id)
	if err != nil {
		return NoteView{Err: err} // the adapter can also see the error
	}
	return NoteView{Note: n}
}
```

A route that needs no data keeps the same shape and ignores `db`:

```go
// routes/about.go
package routes

func Get(db *data.Scope) AboutView { return AboutView{} }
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

`app.Config.Routes` stays `func(*router.Router)`. With backward compatibility off
the table, a second public field (`RoutesDB func(*router.Router, *data.DB)`) is
also acceptable; the one-line closure is kept because it needs no new framework
API and reads fine. Revisit if every app writes the same closure.

## 5. Scanner rules

Read the signature as a fixed prefix, then the rest:

| Position | Role | Rule |
|---|---|---|
| 0 | scope | pointer to the framework `data` package's `Scope`; any import alias works |
| 1+ | path params | matched by name against `{param}` in the pattern; type `string`, `int`, or `int64` |
| after that | form input | at most one; becomes `form.Bind[T](c)`, and `f.Value` is passed |

The scope is not searched for, so there is nothing to disambiguate. A missing or
wrong first parameter is reported by the scanner in one line ("missing scope
parameter; the first parameter must be db *data.Scope"), because the compiler
error for the same mistake points into generated code and says nothing about the
convention.

Reserved: the path parameter name `db` (see E9). Position 1 is reserved for
`*core.Context` if that injection lands later.

## 6. Edge cases and outcomes

| # | Signature / situation | Outcome |
|---|---|---|
| E1 | `Get(db *data.Scope) HomeView` | works; `db` unused is allowed |
| E2 | `Get(db *data.Scope, id int64)` | works; scope + path param |
| E3 | `Post(db *data.Scope, in NoteForm)` | works; scope + form; 422 on invalid form |
| E4 | `Get(id int64)` | **error**: first parameter must be `db *data.Scope` |
| E5 | `Get(a, b *data.Scope)` | **error**: only the first parameter is the scope |
| E6 | `Get(db data.Scope)` | **error**: scope must be a pointer |
| E7 | `Get(db *d.Scope)` where `d` aliases the framework `data` | works |
| E8 | `Get(db *otherpkg.Scope)` | **error**: names the expected type and package |
| E9 | route file `[db].go` | **error**: `db` is reserved for the request scope |
| E10 | route `[id].go`, `Get(db *data.Scope, id string)` | works; path param types stay `string`/`int`/`int64` |
| E11 | `Get(_ *data.Scope)` or an unnamed first param | works; passed positionally, unused |
| E12 | two handlers in one file | both take the scope; each adapter has its own `scope :=` |
| E13 | app where no route reads data | still `Register(r, db)`, `db` still required |
| E14 | `Register(r, nil)` | **panic at boot**, naming the first route bound (per `0007`) |
| E15 | handler also needs `*core.Context` | not in this slice; that route stays on explicit `router` registration |
| E16 | `DELETE` handler | unchanged: must return `core.Response` or set `//cozy:view` |
| E17 | returns `(NoteView, error)` | unchanged: the error goes through `c.Error` |
| E18 | scope plus two form-like params | **error**: at most one input param |
| E19 | route files carrying `//go:build cozygen` | glue imports them, so the tag must be deleted when a dir is migrated (not a generator error) |
| E20 | nested route dir (`routes/notes/[id]/edit.go`) | same rules; each package imports `data` |
| E21 | request cancelled mid-handler | the data error reaches `c.Error`; no change |
| E22 | `scope.Tx(...)` inside a handler | supported; do not build a second scope inside the tx |
| E23 | parallel requests | one scope each; no shared state in the glue |
| E24 | regenerate twice | byte-identical output (golden test) |
| E25 | route dir with no data route | still gets the `scope :=` line (uniform glue) |
| E26 | handler body never mentions `db` (`db` declared, unused) | fine for the compiler; `go vet` does not flag unused params |
| E27 | second handler in the same file declares a different first type | **error** on that handler, not the file |

## 7. Error messages

Follow the existing `routegen: <file>: <func>: …` shape:

- `routegen: routes/about.go: Get: missing scope parameter; the first parameter must be db *data.Scope`
- `routegen: routes/notes/index.go: Post: scope parameter must be *data.Scope, got data.Scope`
- `routegen: routes/notes/index.go: Post: first parameter must be db *data.Scope, got *otherpkg.Scope`
- `routegen: routes/[db].go: path parameter "db" is reserved for the request scope`
- `routegen: routes/notes/index.go: Post: at most one input param is supported, got 2`

## 8. Generation lifecycle

`cozy routes --gen` writes `gen/routes_gen.go` (gitignored). `gen/` is a normal
package, so normal `go build` compiles it once it exists; a fresh clone needs one
generation step before it builds. Wiring generation into `cozy dev` and a
`go:generate` line is todo item 2 and stays out of this slice.

Route files themselves are ordinary Go files that must build, because the glue
imports them. The `cozygen` build tag was a temporary guard for the sketch dirs;
migrating a dir means deleting the tag.

## 9. Alternatives considered

- **Ambient package global.** `db` as a `var` built with `context.Background()`.
  Rejected: loses cancellation, invites cross-request reuse, cannot be isolated
  in tests.
- **Goroutine-local scope.** Not available in Go without `unsafe` tricks.
  Rejected.
- **`(c *core.Context, db *data.Scope)` dual parameter.** Rejected: puts the
  framework type back in every handler, which is what this removes.
- **Scope optional, found by type in any position** (this doc, rev 1). Rejected:
  import resolution, a position rule, and six error cases to allow omitting one
  word.
- **Generator inserts the parameter into the source.** Write `func Get(id int64)`
  and let the generator turn it into `func Get(db *data.Scope, id int64)`. This
  cannot work as stated: the body reads `db`, so the value must enter through
  something the declaration names. There are only four doors (parameter, local,
  package var, closure capture) and three of them are the ambient state we
  rejected. To use a parameter, the generator must produce a *different* file
  from the one being edited, which leaves one of two worlds: (a) the source file
  does not compile and `gopls` paints it red for as long as it exists, or (b) the
  generator edits hand-written source in place on every run. Both replace "this
  is plain Go" with "this is a template that looks like Go", losing jump-to-
  definition from the route file, honest stack traces, and diffable source. The
  `c *core.Context` and `r *router.Router` comparison does not apply: those are
  typed by the author too, in the signature and in `Register`.
- **`app.Config.RoutesDB`.** Acceptable now that compatibility is free, but the
  closure is one line; kept out until it repeats.
- **`Register(r, func(context.Context) *data.Scope)`.** Rejected: one obvious
  path, and `db.With` is already the factory.

## 10. Cross-cutting concerns

- **Security.** The scope comes from the request context, so per-request
  authorization written in a handler applies. No global handle means a handler
  cannot read another request's identity by accident.
- **Concurrency.** One scope per request, created inside the adapter; nothing in
  the glue is shared mutable state.
- **Observability.** Request id and logging stay on `core.Context`; not injected
  in this slice.
- **Performance.** One small allocation per request; no reflection.
- **Frugality.** Zero new dependencies; `go/parser`/`go/ast` already used.

## 11. Test plan

1. **Scanner table tests.** One case per row the scanner can see (E4–E11, E18,
   E27): expected error text. Emitter tests cover the rest.
2. **Emitter tests.** Golden output for: scope only, scope + path, scope + form,
   no-data route, nil-db panic branch, import pruning, and `Register(r, db)`.
3. **Determinism.** Emit twice, compare bytes (E24).
4. **Integration.** Migrate `examples/notes_app`: delete the `cozygen` tags, add
   `db` to each handler, generate glue, boot with
   `Routes: func(r *router.Router) { cozygen.Register(r, db) }`, keep the
   existing index/show/404/CSRF/create-delete tests green.
5. **Repo gates.** `go build ./...`, `go vet ./...`, `gofmt -l`, `go test ./...`.

## 12. Migration and compatibility

- Generated `Register` changes signature: `Register(r)` → `Register(r, *data.DB)`.
  Only generated call sites exist.
- Every route handler gains a first parameter. There are three route dirs today
  (two sketches, one in `examples/notes_app`) plus testdata.
- `examples/app` stays out of scope; it does not build.

## 13. Open questions for review

1. **Per-model accessors.** `db.Notes.All()` versus `db.Table[Note]().All()`.
   Table call: no codegen, one spelling for every type including local ones, but
   the type parameter repeats at every call site. Accessor: shortest call site,
   matches `db.Notes` in the sketches, but needs generated code against the model
   set, gives two ways to reach a table, and fails for ad-hoc types. Not in this
   slice either way.
2. **Miss shape.** `FindOrFail` returns `(Note, error)`. A panic-on-miss form
   shortens the call site but turns a 404 into a panic. This doc keeps
   `(M, error)`, which the adapter already turns into a 404.
