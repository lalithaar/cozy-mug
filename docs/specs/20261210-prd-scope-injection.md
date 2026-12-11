# PRD — Request scope injection for file routes (ADR 0024)

- Status: draft, for review before implementation
- Date: 2026-12-10 (rev 6: per-directory generated files; built)
- Related: `docs/decisions/0024-file-routes-codegen-dx.md`, `docs/specs/20261210-design-scope-injection.md`
- Tracking: `docs/todo-codegen-dx.md` items 3 and 5

## 1. Problem

ADR 0024 says handlers are ordinary exported functions in `routes/`, with the
wiring generated. A handler still needs a database handle. Today it has only two
options, and both are wrong for this project:

- A package-level `*data.DB` global. The handler then has no request context, so
  cancellation and deadlines are lost, and one request's state can leak into
  another.
- Take `*core.Context` and use `data.Table[M]().…(c.R.Context())`. That works,
  but it is exactly the explicit wiring the ADR exists to remove, and it puts the
  framework type back in every handler signature.

The fork was opened in ADR 0024 and closed on 2026-12-10: the scope is
**injected**, not ambient state. The generator binds it inside its own adapter, so
the author writes `db.Table[Note]()` and declares no parameter:

```go
r.Get("/notes/{id}", func(c *core.Context) core.Response {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	...
	db := appDB.With(c.R.Context())
	// your body, unchanged
})
```

Route files are generator input (`//go:build cozygen`), so `go build` never
compiles them and never reports them.

## 2. Users and use cases

- **Route handler author.** Writes `func Get(id int64) NoteView` and calls
  `db.Table[Note]().FindOrFail(id)` with no `ctx` argument. The generator declares
  `db`; the author maintains no injected parameter.
- **App author.** Calls `cozygen.Register(r, appDB)` once and keeps owning the
  handle, so tests can open their own database.
- **Generator author (us).** Needs one rule for inlining a handler body into an
  adapter, so the scanner and the emitter cannot disagree.

## 3. Requirements

**Must**

- R1. Every handler reads its data through `db`, a local the generator declares in
  the adapter and binds to that request's context. No handler declares it.
- R2. No ambient or global request state. Every data call in a generated handler
  carries the request context.
- R3. The scanner classifies each authored parameter by one documented rule, and
  rejects a declared scope with a clear error.
- R4. The generated files compile, are gofmt'd, deterministic, and safe to delete
  and regenerate: one `zz_gen.go` per route directory, plus `gen/routes_gen.go`.
- R5. A route that needs no data declares no parameters and does not use `db`. It
  still works, and the glue stays uniform: the closure still declares `db`.
- R6. Failing fast at boot is allowed when wiring is wrong (per `0007`); failing
  silently at request time is not.

**Should**

- R7. A handler keeps its own `return` statements unchanged. The generator wraps
  the body, it does not rewrite it.
- R8. The adapter sits in the route directory, so a handler's own types resolve
  there. `gen/` holds only the aggregate that calls each directory.

**Won't (this slice)**

- No injection of session, flash, current user, logger, or settings. Those need
  more thought (flash mutates and must be committed; current user is auth work)
  and handlers that need them stay on the explicit `func(*core.Context)` escape
  hatch.
- No typed redirect return, no create/redirect-or-rerender union, no typed view
  index. Those are separate ADR 0024 items.
- No ambient variadic `...any` context bag. Explicit injection only.

## 4. Success criteria

- `cozy routes --gen` writes one `gen/routes_gen.go` with `Register(r, appDB)`, and
  every adapter declares `db` and calls the handler body inline.
- After the generate step: `go build ./...`, `go vet ./...`, `go test ./...` green
  on the branch, and a temp app proves the emitted glue compiles against this repo.
- Edge cases in the design doc each have either a test or an explicit "rejected
  with this error" test.
- Regenerating twice produces byte-identical output.
- A reader of the design doc can predict what the generator emits for any
  signature without reading `internal/routegen`.

## 5. Risks

- **Signature churn.** `Register` gains a parameter. Any app that already calls
  the old signature breaks. Today only the example and tests do, so the cost is
  small, but the generated signature becomes public API for apps.
- **Hidden capture.** A handler could still stash `db` in a package variable. We
  cannot prevent it; we document it as a bug and keep the convention visible.
- **Scope creep of the injected set.** Once one framework value is injected, every
  later request-scoped feature wants one. The design doc fixes the rule now so
  additions are explicit.
- **Build tag required.** Every route file carries `//go:build cozygen`. Without
  it the file compiles as normal Go and fails on undefined `db`, which reads as a
  strange error. The scanner reports it first, with the fix in the message.
- **Editor support.** `gopls` reports `db` undefined in every route file. True
  before this slice too. A framework editor is separate work, not this PRD.
- **Type reachability.** A type declared in a tagged file is never compiled, so
  `NoteView` would be undefined in the generated adapter. View and form types live
  in an untagged file in the same directory (design doc 13.1).
- **Naming change.** Member routes moved from `[id].go` to `id.go`, because Go
  rejects a bracketed file name or directory in any path that compiles. Apps that
  used the bracket name must rename the file.
- **No nested param.** A directory segment is always literal, so
  `/notes/{id}/comments` has no shape yet. Not needed today.

## 6. Rollout

Trunk-based: this is a short-lived branch off `main`; docs are reviewed here,
implementation lands on the same branch in small commits, and one PR merges to
trunk. Docs first, code second, so the edge cases are agreed before the emitter
is rewritten.

## 7. Decisions taken in review (2026-12-10)

- **The generator inlines the body and declares `db`** (rev 5, human sign-off).
  The author writes no scope parameter, nothing is generated in the route tree, and
  the body appears once, inside the adapter closure. Superseded: rev 1–2 (author
  writes `db *data.Scope` first) and rev 4 (generated copy per route dir, which I
  recorded by mistake). Reasoning is kept in the design doc, sections 9 and 14.
- Member route files are named after the param (`id.go` serves `/notes/{id}`), and
  `index.go` is the collection. Brackets are gone: Go rejects them in any compiled
  path. Design doc 13.2.
- One `Register` signature even when no route reads data:
  `Register(r *router.Router, appDB *data.DB)`, and it panics at boot on a nil
  handle.
- A declared scope is an error, in any form: named `db`, or typed `*data.Scope`.
- Injection is by name, not by position. A later injected value is one more local
  the generator declares.
- Backward compatibility is not a goal while the framework is internal, so a
  signature change is free when it makes the shape simpler.
- Buildability by plain `go build` is not a requirement: a compile step runs
  before build, as already planned.

## 8. Open questions for review

- Where do view and form types live, so the inlined body can name them from
  `gen/`? Design doc 13.1.
- ~~Per-model accessors (`db.Notes.All()`) on top of `db.Table[Note]()`: build them
  or not?~~ Carried to its own slice: `docs/specs/20261211-prd-db-accessor.md` +
  design doc. Review on 2026-12-11 decided the accessor replaces
  `db.Table[Note]()`.
- `FindOrFail` returns `(Note, error)`. Keep it, or add a panic-on-miss form?
