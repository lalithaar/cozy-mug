# PRD — Request scope injection for file routes (ADR 0024)

- Status: draft, for review before implementation
- Date: 2026-12-10
- Related: `docs/decisions/0024-file-routes-codegen-dx.md`, `docs/specs/design-scope-injection.md`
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

The fork was opened in ADR 0024 and closed on 2026-12-10: the scope is an
**injected parameter**, not ambient state.

## 2. Users and use cases

- **Route handler author.** Writes `func Get(id int64) NoteView` and calls
  `db.Table[Note]().FindOrFail(id)` with no `ctx` argument. The generator
  declares `db`; the author maintains no injected parameter.
- **App author.** Calls `cozygen.Register(r, store.db)` once and keeps owning the
  handle, so tests can open their own database.
- **Generator author (us).** Needs one clear rule for classifying a handler
  parameter, so the scanner and the emitter cannot disagree.

## 3. Requirements

**Must**

- R1. Every handler reads its data through `db`, a value the generator declares
  and binds to a scope for that request's context. No handler declares it.
- R2. No ambient or global request state. Every data call in a generated handler
  carries the request context.
- R3. The scanner classifies each parameter by a single, documented rule, and
  rejects ambiguous signatures with a clear error.
- R4. The generated code compiles, is gofmt'd, deterministic, and safe to delete
  and regenerate.
- R5. Route files that do not need the database keep working unchanged (no `data`
  import in the generated file if no route uses it).
- R6. Failing fast at boot is allowed when wiring is wrong (per `0007`); failing
  silently at request time is not.

**Should**

- R7. A handler that needs no data keeps the same shape and ignores `db`, so there
  is one signature shape to read and one name to remember.
- R8. The dry-run table (`cozy routes`) shows which routes receive a scope.

**Won't (this slice)**

- No injection of session, flash, current user, logger, or settings. Those need
  more thought (flash mutates and must be committed; current user is auth work)
  and handlers that need them stay on the explicit `func(*core.Context)` escape
  hatch.
- No typed redirect return, no create/redirect-or-rerender union, no typed view
  index. Those are separate ADR 0024 items.
- No ambient variadic `...any` context bag. Explicit parameter only.

## 4. Success criteria

- One app (`examples/notes_app`) boots on a generated `Register(r, db)` and serves
  routes whose handlers take `*data.Scope`, with no global DB.
- `go build ./...`, `go vet ./...`, `go test ./...` green on the branch.
- Edge cases in the design doc each have either a test or an explicit "rejected
  with this error" test.
- Regenerating twice produces byte-identical output.
- A reader of the design doc can predict what the generator emits for any
  signature without reading `internal/routegen`.

## 5. Risks

- **Signature churn.** `Register` gains a parameter. Any app that already calls
  the old signature breaks. Today only the example and tests do, so the cost is
  small, but the generated signature becomes public API for apps.
- **Hidden capture.** A handler could still stash the scope in a package variable.
  We cannot prevent it; we document it as a bug and keep the convention visible.
- **Scope creep of the injected set.** Once one framework value is injected, every
  later request-scoped feature wants one. The design doc fixes the rule now so
  additions are explicit.
- **Build tag confusion.** Route files that are generator input but also must
  compile (the glue imports them) are easy to mix up.

## 6. Rollout

Trunk-based: this is a short-lived branch off `main`; docs are reviewed here,
implementation lands on the same branch in small commits, and one PR merges to
trunk. Docs first, code second, so the edge cases are agreed before the emitter
is rewritten.

## 7. Decisions taken in review (2026-12-10)

- Position: **always first**, mandatory in every handler. Free position is dropped.
- One `Register` signature even when no route reads data: `Register(r, *data.DB)`.
- A scope passed by value (`data.Scope`) is rejected.
- **The generator writes the scope parameter** (rev 4). The author writes no
  scope parameter; the generator emits a copy of each handler in
  `routes/<dir>/zz_gen.go` with `db *data.Scope` prepended, and the authored file
  carries `//go:build cozygen`. Reasons: route files are generator input either
  way, and a generated parameter cannot be got wrong or get out of sync.
- Backward compatibility is not a goal while the framework is internal, so a
  signature change is free when it makes the shape simpler.
- Buildability by plain `go build` is not a requirement: a compile step runs
  before build, as already planned.

## 8. Open questions for review

- Per-model accessors (`db.Notes.All()`) on top of `db.Table[Note]()`: build them
  or not? The generated `db` makes the type a generator choice, so this changes
  no authored file.
- `FindOrFail` returns `(Note, error)`. Keep it, or add a panic-on-miss form?
