# Design — Scope injection into file-route handlers

- Status: draft, for review before implementation
- Date: 2026-12-10 (rev 6: per-directory generated files; built)
- Related: ADR 0024, `docs/specs/20261210-prd-scope-injection.md`
- Code today: `internal/routegen/routegen.go` (scanner), `internal/routegen/emit.go`
  (emitter), `data/scope.go`, `cmd/cozy/routes.go`

## 1. Context and scope

ADR 0024 makes file routes the convention and generates the wiring. The scope
fork is closed: a handler reads its data through `db`, and the generated glue
binds `db` per request from the app's `*data.DB`.

This doc fixes the rules: the authored handler shape, what the generator emits,
every edge case and its outcome, the error text, and the test plan. It covers
this slice only. The framework is internal, so signatures may change freely;
backward compatibility is not a constraint.

A route file carries the `//go:build cozygen` tag, so `go build` never compiles it. The generator reads the file, inlines the  handler body into its adapter closure, and declares `db` there. The author writes no scope parameter and maintains no signature:

```go
r.Get("/notes/{id}", func(c *core.Context) core.Response {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	...
	db := appDB.With(c.R.Context())
	// your body, unchanged
	v := ...
})
```

**Rev 6 (built).** The inlined adapter is written into the route directory, as
`routes/<dir>/zz_gen.go`, in the route package, so the handler's own types and
imports resolve there; `gen/routes_gen.go` is a thin aggregate that calls each
directory's `Register`. That resolves open question 13.1 (types live in an
untagged file in the same directory) and exposes 13.2: a bracketed name cannot
appear in any path that compiles.

## 2. Goals and non-goals

**Goals**

- One handler shape, readable at a glance, with no ambiguity to resolve.
- The author writes no injected parameter and maintains no signature the
  generator also depends on.
- One generated adapter file per route directory, plus the aggregate in `gen/`.
- The handler's own types resolve without being copied or moved.
- Generated glue that is obvious, deterministic, gofmt-clean, and type-checked by
  the compiler rather than by the scanner.
- Explicit, testable behavior for every wrong signature.

**Non-goals**

- Injecting any other framework value (session, flash, user, logger, config), or
  a `*core.Context` parameter.
- Per-model accessors (`db.Notes.All()`). Separate decision, see section 13.
- Changing the data layer. `data.Scope` exists and is tested.
- Migrating `examples/notes_app` in this slice; its route stubs are not real
  bodies yet (section 11).
- Any runtime reflection, container, or DI library.

## 3. Decision summary

1. **The author does not declare the scope.** A handler declares only path params
   and the optional form input: `func Get(id int64) NoteView`.
2. **`db` is the reserved name of the request scope.** The generator inlines the
   body into the adapter and declares `db`: `db := appDB.With(c.R.Context())`. A
   declared parameter named `db`, or typed `*data.Scope`, is an error (E4, E5, E9).
3. **The body is inlined, not copied into a second function.** The body becomes a
   function literal of the handler's declared return types, called at once, so
   `return` statements stay exactly as written.
4. **The adapter lives in the app copy**, as `gen/app/routes/<dir>/zz_gen.go`,
   in the route package's package, so the handler's types and imports resolve
   there without a generated file landing in the source tree (rev 6, supersedes
   "in the route directory"). `gen/routes_gen.go` is a thin aggregate: it calls
   each copied directory's `Register(r, appDB)`, sorted by import path.
5. Everything else in the signature is unchanged: path params matched **by name**
   against `{param}`, then at most one form input (`form.Bind`).
6. The generated entry point is `Register(r *router.Router, appDB *data.DB)`.
7. `Register` panics at boot when `appDB == nil`, naming the first route bound.
8. A route that uses no data keeps the same shape and ignores `db`. The closure
   emits `_ = db`, so one rule covers every route and the output stays uniform.
9. Injection is by **name, not by position**. A later injected value (`ctx`,
   `session`) is one more local the generator declares, so nothing is numbered or
   reordered.

## 4. API surface

Route file, the author's code, not compiled:

```go
//go:build cozygen

// routes/notes/[id].go
package notes

func Get(id int64) NoteView {
	n, err := db.Table[Note]().FindOrFail(id)
	if err != nil {
		return NoteView{Err: err}
	}
	return NoteView{Note: n}
}
```

A route that needs no data keeps the same shape and ignores `db`:

```go
//go:build cozygen

// routes/about.go
package routes

func Get() AboutView { return AboutView{} }
```

Its view and form types live in a file without the tag, in the same directory
(`routes/notes/views.go`), so the compiled package has them:

```go
package notes

type NoteView struct {
	Note Note
	Err  error
}
```

Generated, in the app copy (`gen/app/routes/notes/zz_gen.go`):

```go
package notes

func Register(r *router.Router, appDB *data.DB) {
	// GET /notes/{id}
	r.Get("/notes/{id}", func(c *core.Context) core.Response {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil {
			return c.Error(core.NotFound(err))
		}
		db := appDB.With(c.R.Context())
		_ = db
		v := func() NoteView {
			n, err := db.Table[Note]().FindOrFail(id)
			if err != nil {
				return NoteView{Err: err}
			}
			return NoteView{Note: n}
		}()
		return c.Render(http.StatusOK, "notes/show", &v)
	})
}
```

Generated aggregate (`gen/routes_gen.go`):

```go
func Register(r *router.Router, appDB *data.DB) {
	if appDB == nil {
		panic("cozygen: Register(r, nil): GET / needs a database handle")
	}
	r0.Register(r, appDB)
	r1.Register(r, appDB)
}
```

App call site:

```go
app.Run(app.RunConfig{
	...
	Routes: func(r *router.Router) { cozygen.Register(r, appDB) },
})
```

`Register`'s parameter is named `appDB`, not `db`, so it never reads as the
per-request scope. `app.Config.Routes` stays `func(*router.Router)`.

The literal's result list is the handler's: one value, or `(V, error)`, or
`core.Response`. For `(V, error)` the generator keeps today's shape: `v, err :=
func() (V, error) { ... }()`, then `c.Error(err)`.

## 5. Scanner rules

The scanner reads the authored file and classifies the parameters the author
wrote. The scope is not among them; it is a local in the generated closure.

| Position | Role | Rule |
|---|---|---|
| any, by name | path param | name matches `{param}` in the pattern; type `string`, `int`, or `int64` |
| leftover | form input | at most one; becomes `form.Bind[T](c)`, and `.Value` is passed |
| never | scope | a param named `db`, or typed `*data.Scope`, is an error |
| file | build tag | `//go:build cozygen` is required |

The scanner reads the inlined body too, for two reasons: to collect the
identifiers that decide which imports `gen/` needs (E30), and to report a body
that declares its own `db` (E28).

## 6. Edge cases and outcomes

| # | Signature / situation | Outcome |
|---|---|---|
| E1 | `Get()` with a body that uses `db` | works; `db` is a closure local |
| E2 | `Get(id int64)` using `db` | works; scope + path param |
| E3 | `Post(in NoteForm)` using `db` | works; scope + form; 422 on invalid form |
| E4 | `Get(db *data.Scope, id int64)` | **error**: do not declare the scope; the generator adds it |
| E5 | `Get(a, b *data.Scope)` | **error**: same rule, reported once for the first such param |
| E6 | `Get(db data.Scope)` | **error**: same rule, the message names the pointer form |
| E7 | body writes `db.Table[Note]()` | works: the closure declares `db` |
| E8 | `Get(scope *otherpkg.Scope, id int64)` | **error**: a scope-like param is not supported; `db` is the reserved name |
| E9 | member file `db.go`, or a path param named `db` | **error**: `db` is reserved for the request scope |
| E10 | member file `id.go`, `Get(id string)` | works; path param types stay `string`/`int`/`int64` |
| E11 | `Get(_ int64)` or an unnamed param | **error**: path params are matched by name, so the file must name them |
| E12 | two handlers in one file | each adapter has its own `db :=` line |
| E13 | app where no route reads data | still `Register(r, appDB)`, `appDB` still required |
| E14 | `Register(r, nil)` | **panic at boot**, naming the first route bound (per `0007`) |
| E15 | handler also needs `*core.Context` | not in this slice; that route stays on explicit `router` registration |
| E16 | `DELETE` handler | unchanged: must return `core.Response` or set `//cozy:view` |
| E17 | returns `(NoteView, error)` | unchanged: the error goes through `c.Error` |
| E18 | two input-like params | **error**: at most one input param |
| E19 | handler file missing `//go:build cozygen` | **error**: the scanner names the file. A file with no verb handler (view and form types) needs no tag and is compiled normally. |
| E20 | nested dir (`routes/notes/edit/index.go`) | works; directory segments are literal, so `/notes/edit`. A param comes only from a member file, so `/notes/{id}/comments` is not expressible yet. |
| E21 | request cancelled mid-handler | the data error reaches `c.Error`; no change |
| E22 | `db.Tx(...)` inside a handler | supported; do not build a second scope inside the tx |
| E23 | parallel requests | one scope each; nothing in the glue is shared |
| E24 | regenerate twice | byte-identical output (golden test) |
| E25 | route dir with no data route | the closure still declares `db` and `_ = db` (uniform glue) |
| E26 | `db` unused in the body | `_ = db` keeps the closure compiling with no warning |
| E27 | route file has a package-level `var db` | the closure's `db` shadows it inside the body; documented, not an error |
| E28 | body declares its own `db` | **error** in generated code; `db` is reserved |
| E29 | body names a type declared in the route package (`NoteView`) | see section 13; the type must be reachable from `gen/` |
| E30 | body names a package (`data`, `core`, a model package) | its import is copied to `gen/`, pruned to the identifiers the bodies use |
| E31 | two route files in one dir declare the same verb | **error**: duplicate handler (unchanged) |
| E32 | handler written before generation runs | `gopls` reports `db` undefined; not a build error, the file is excluded |
| E33 | `gofmt`/`go vet` over the repo | sees `gen/`, not the route files (unchanged from before this slice) |
| E34 | generated glue missing (fresh clone) | the app fails to build until generation runs; `cozy dev` and CI generate first |
| E35 | file `[id].go`, or dir `[id]/` | **error**: a bracketed name cannot be an import path; rename it to `id.go`. Bracket names are no longer supported. |
| E36 | view or form types sit in the tagged file | **error** in generated code: `undefined: NoteView`. They belong in an untagged file in the same directory. |

Rev 2 made the scope the first parameter and treated a missing or misordered one
as an error. Rev 5 makes a declared scope an error instead, because the scope is
no longer a parameter. The old "position 1 is reserved for `*core.Context`" rule
is superseded: injected values are names the generator declares.

## 7. Error messages

Follow the existing `routegen: <file>: <func>: …` shape:

- `routegen: routes/about.go: Get: do not declare the scope; the generator adds db`
- `routegen: routes/notes/index.go: Post: scope parameter type must be *data.Scope, got data.Scope`
- `routegen: routes/[db].go: path parameter "db" is reserved for the request scope`
- `routegen: routes/notes/index.go: Post: at most one input param is supported, got 2`
- `routegen: routes/notes/[id].go: route files are generator input; add the //go:build cozygen tag`
- `routegen: routes/notes/[id].go: Get: body declares db; that name is reserved for the request scope`

## 8. Generation lifecycle

Order:

1. Scan the route files: handler files (`//go:build cozygen`) and the untagged
   type files beside them.
2. Write `routes/<dir>/zz_gen.go` per directory: `Register(r, appDB)`, one adapter
   per route with the body inlined and `db` declared in the closure.
3. Write `gen/routes_gen.go`: the aggregate that calls each directory.
4. Build.

Both outputs come from one scan, so the only ordering constraint is
generate-then-build, which the custom compile step provides. Rev 3 listed the
generated package existing before build as a cost; it is the same single step.
`zz_gen.go` can be gitignored, but then the route packages do not compile until
generation runs.

`gen/` stays gitignored. `cozy dev` regenerates on change; CI runs the same
generate step before `go build` and `go test`. A plain `go test ./...` on a fresh
clone does not regenerate.

**Assumption withdrawn (rev 3).** Rev 2 required route files to build with plain
`go build`. The human does not require that, and a compile step is expected. So
buildability is not a design constraint. What remains true: a file that is not
type-checked gives no completion on `db.`, no rename, and no jump-to-definition
while the handler is being written, and `gopls` reports `db` undefined in the
authored file. Accepted: standard `gopls` does not work on route files, before
this slice and after it.

## 9. Alternatives considered

- **Ambient package global.** `db` as a `var` built with `context.Background()`.
  Rejected: loses cancellation, invites cross-request reuse, cannot be isolated
  in tests.
- **Goroutine-local scope.** Not available in Go without `unsafe` tricks.
  Rejected.
- **`(c *core.Context, db *data.Scope)` dual parameter.** Rejected: puts the
  framework type back in every handler, which is what this removes.
- **Scope optional, found by type in any position** (rev 1). Rejected: import
  resolution, a position rule, and six error cases to allow omitting one word.
- **Author writes the parameter** (rev 2, section 14 variant A). Rejected: the
  author maintains a signature the generator also depends on, for no gain in a
  framework whose route files are not compiled anyway.
- **Generated copy per route directory** (rev 4, section 14 variant B).
  Superseded: it writes files into the route tree and keeps a second copy of every
  body, and it buys nothing the inline form does not have.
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
- **Frugality.** Zero new dependencies; `go/parser`/`go/ast`/`go/printer` already
  used.

## 11. Test plan

1. **Scanner table tests.** One case per row the scanner can see (E4–E6, E8, E9,
   E11, E18, E19, E28): expected error text.
2. **Emitter tests.** Golden output for: no-param route, path param, form input,
   no-data route, `(V, error)`, `core.Response`, nil-handle panic branch, import
   pruning, and the inlined body with `db`.
3. **Body fidelity.** The inlined body keeps comments and statement order; a
   second run changes no bytes (E24).
4. **Real compile.** A temp module with `replace` to this repo: write route files,
   generate, then `go build` and `go vet`. Done for this rev: `routes/index.go`
   plus an untagged types file plus `routes/notes/index.go` (form input) generated
   clean and built. A `[id].go` member route does not build, see 13.2. Not a
   committed test until the generate step is wired.
5. **Repo gates.** Generate, then `go build ./...`, `go vet ./...`, `gofmt -l`,
   `go test ./...`.

`examples/notes_app` moves onto this path after its route stubs hold real bodies
(`HomeView`/`NoteForm` are not defined yet). Until then its handlers stay in
`store.go` and the app keeps its tests.

## 12. Migration and compatibility

- Generated `Register` changes signature: `Register(r)` →
  `Register(r, *data.DB)`. Only generated call sites exist.
- Every route handler loses any declared scope param and stops importing `data`
  for it.
- Three route dirs today (two sketches, one in `examples/notes_app`) plus
  testdata. None of them is generated yet.

## 13. Open questions for review

1. **Where do view and form types live?** Resolved in rev 6: in a file without
   the build tag, in the same route directory. The generated adapter sits in that
   package, so the names resolve with no import and no copy. A file with no verb
   handler is not generator input, so the scanner skips it and it compiles
   normally. A type may also come from the app package, if the route file imports
   it; the generated file copies that import.
2. **Member routes are named after their param.** Resolved in rev 6 after Go
   rejected brackets: `[id].go` fails as an input file name and `[id]/` fails as
   an import path, and the route directory now has to compile. So `index.go` is
   the collection and any other file is a member whose name is the path param:
   `routes/notes/id.go` serves `/notes/{id}`. A trailing or leading marker was
   rejected: `_id.go` is ignored by the go tool and reads as a leftover, and the
   plain name already carries the param.

   Consequence: a param can only come from a member file, because a directory
   segment is always literal. `/notes/{id}/comments` is therefore not expressible
   yet; it needs its own convention. Nothing in the framework needs it today.
2. **Per-model accessors.** `db.Notes.All()` versus `db.Table[Note]().All()`.
   Cheap to add: `db` is a generated local, so its type is a generator choice and
   no authored file changes. Cost: two ways to reach a table. Not in this slice.
3. **Miss shape.** `FindOrFail` returns `(Note, error)`. A panic-on-miss form
   shortens the call site but turns a 404 into a panic. This doc keeps
   `(M, error)`, which the adapter already turns into a 404.

## 14. Fork history: who writes the `db` value

**Resolution (2026-12-10, human sign-off): the generator inlines the body and
declares `db` in the adapter closure.** Rev 5. The author writes no scope
parameter, no generated file lands in the route tree, and the body is copied
nowhere: it is re-emitted once, inside the closure that serves it.

**A. The author writes the parameter** (rev 2): `func Get(db *data.Scope, id int64)`.
The file compiles and the editor completes `db.`. Rejected: the author maintains a
signature the generator also depends on, in files that are not compiled anyway.

**B. The generator writes a copy in the route package** (`zz_gen.go`, rev 4).
Written into the route tree, same body text twice, and the copy has to be
gitignored or committed. Rejected: it buys nothing over the inline form. Rev 4
recorded this as the decision by mistake; the human's sign-off was for the
inlined shape in section 1.

**C. The generator inlines the body** (chosen). `db` is a closure local, so the
handler keeps its own `return` statements and needs no wrapper function. The cost
is section 13.1: a type declared in the route file is not importable from `gen/`.

Rev 3 asked what "the authored file is not compiled" means. It means only that
`go build` never sees the file (the build tag excludes it), because the file is
generator input. It is not an error. The custom compile step was already decided,
so this is the normal path and not a compromise.

**Rev 6 (2026-12-11, human sign-off): the whole app is copied into `gen/app`.**
Human: "everything is clean copied into gen dude like you should be able to run
the compiler with only gen/ visible instead of depending on src/ beyond generation
+ copy step". So the adapter moves out of the source tree, and the source tree is
generator input only. `cozy routes --gen` rebuilds `gen/app` from scratch, points
every import of an app package at the copy, and writes the handle so it names the
copy's model packages. `go build ./gen/app` needs nothing from the source tree;
`routes/` holds only view types and never a generated file. Details in
`docs/decisions/0024`. The rev 5 clause "nothing is generated in the route tree"
now reads "nothing is generated in `routes/`": the copy under `gen/` is the
compiled app.
