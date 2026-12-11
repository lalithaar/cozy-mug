# PRD — Per-model data accessors (`db.Notes`) instead of `db.Table[Note]()`

- Status: draft, for review before implementation
- Date: 2026-12-11 (rev 2: open questions answered)
- Related: `docs/decisions/0016-data-model-first.md` (amended by the ADR this
  slice opens), `docs/specs/20261210-prd-scope-injection.md` (injects `db`),
  `docs/specs/20261211-design-db-accessor.md`
- Tracking: `docs/todo-codegen-dx.md` item 3 ("request/app-scoped generated
  accessors (`db.Notes.FindOrFail(id)`, `All()`, `Create(&v)`, no ctx arg)")

## 1. Problem

The scope-injection slice gives every handler a `db` bound to the request
context. The call inside the handler is still `db.Table[Note]().All()`.

`db.Table[Note]()` exists because Go has no external receivers: a method on
`*data.DB` cannot be written for `Note` outside the `data` package. So the model
is passed as a type argument at every call site. The cost:

- Every call repeats the model twice — once as the type argument, once in the
  column tokens (`db.Table[Note]().Where(NoteCols.Title.Eq(..))`).
- The type argument is the only thing that makes a listing read as a query. The
  reader sees the plumbing before the intent.
- There is no place to hang model-specific conveniences later (`Published()`,
  a scope) without another type argument.

The desired call site is the one the generated-handler shape already suggests:

```go
notes, err := db.Notes.OrderBy(N.ID.Asc()).All()
n, err := db.Notes.Find(id)
```

## 2. Users and use cases

- **Route handler author.** Writes `db.Notes.All()`, `db.Notes.Find(id)`,
  `db.Notes.Create(&n)` with no `ctx` and no type argument.
- **Store author** (example apps, `examples/notes_app`). Holds `*data.DB` and
  builds the per-request handle once per request, then hands it to the loader.
- **Generator author (us).** Needs one rule that maps a model declaration to one
  accessor name, so the route generator and the model scan cannot disagree.
- **App author.** Gets the accessor from the generate step, not from hand-written
  glue.

## 3. Requirements

**Must**

- R1. `db.Notes` is a field of the per-request data handle, typed
  `*data.ScopedTable[Note]`, and it carries every method the scoped table has
  today: `All`, `One`, `Count`, `Page`, `Find`, `FindBy`, `First`, `Last`,
  `Exists`, `Create`, `Update`, `Save`, `Delete`, `DeleteBy`, `Where`,
  `OrderBy`.
- R2. The accessor name comes from the model's declared table name (`db:"notes"`
  → `Notes`), not from the Go type name. One source of truth; no pluralization
  guessing.
- R3. No authored file calls `Table[M]()`. The entry point is deleted from the
  exported surface (`data.DB.Table`, `data.Scope.Table`), and the query types it
  returned stop being part of the public API.
- R4. The handle is bound once per request from the app's `*data.DB` and the live
  request context, so cancellation and deadlines reach every statement.
- R5. Generation is deterministic: models sorted by table name, one field per
  model, `gofmt`-clean, safe to delete and regenerate.
- R6. Two models that would produce the same accessor name, or an accessor name
  that collides with a method of the handle, is a generate-time error that names
  both sides. It is never silently dropped or renamed.
- R7. Schema generation is untouched: `cozy migrate new` and dev auto-migrate
  keep working without `Table[M]()`. (Design doc 8 records why they already do.)

**Should**

- R8. The generated handle keeps `db.Tx(func(tx *data.Tx) error {...})` and
  `db.Context()` working, because the request scope is embedded in it.
- R9. A missing row on a by-key read returns `core.NotFound`.

**Won't (this slice)**

- No scopes/query macros per model (`db.PublishedNotes`), no model methods.
- No accessor bound to an open transaction (`tx.Notes`). Transactions keep the
  raw `tx.ExecContext` path they have today (design doc 9).
- No change to relations, optimistic locking, timestamps, or migrations.
- No raw-SQL builder. `data.All`/`One`/`Exec` stay the escape hatch.

## 4. Success criteria

- Generated handle in `gen/appdb/` compiles from the model declarations alone, and
  `db := appdb.With(appDB, c.R.Context())` appears in every generated route
  adapter in place of `appDB.With(...)`.
- Every former call site reads `db.Notes.<method>` with no type argument;
  `grep -rn 'Table\[' --include=*.go` matches only `data` internals and this
  slice's own comments/tests.
- `go build ./...`, `go vet ./...`, `go test ./...` green on the branch, plus a
  temp app that proves the shape compiles from outside the repo.
- `cozy migrate new` still writes per-dialect SQL for an app with models.
- `cozy dev` on a model-first app starts and serves a listing, with schema
  auto-applied in dev.
- Edge cases 6.1–6.12 each have a test, or an explicit "rejected with this error"
  test.

## 5. Risks

- **Codegen reaches the data layer.** Until now a model worked without a generate
  step. After this slice `db.Notes` does not exist until the generator runs, and
  a stale generated file names a model that was renamed or deleted. Mitigation:
  the file is one small deterministic file, it is regenerated by `cozy dev`, and
  a missing field is a compile error at the call site, not a runtime surprise.
- **Every call site changes.** About 60 places across `examples/`, `cmd/cozy/
  testdata/`, tests and docs. Doc churn is the larger half: ADR 0016, `AGENTS.md`,
  `README`, `idioms.md`, `roadmap.md`.
- **Name from the table, not the type.** `Note` with table `notes` is obvious; a
  table named `note_tags` gives `db.NoteTags`. A model whose table name is
  unhelpful gets an unhelpful accessor. That is the author's declaration to fix,
  and the error path (6.2) says so.
- **Public API change.** `data.DB.Table`, `data.Scope.Table`, `Table[M]` and
  `Query[M]`   leave the exported surface. Accepted: the framework is internal and
  the previous slice already took the same position. Documented in ADR 0016's
  amendment.
- **Import cycle trap.** The handler package cannot import the package that
  imports it. The aggregate `gen/routes_gen.go` imports the route directories, so
  the handle must not live in `gen/`. Design doc 5.3 fixes the layout for this
  reason.
- **Transaction gap becomes visible.** `tx.Notes` does not exist, and after
  `Table[M]()` is gone a multi-statement write has no fluent path inside `Tx`
  (today it has `Table[M]` only outside a tx anyway — no regression, but the gap
  reads larger once the accessor is the only shape).

## 6. Rollout

Trunk-based on `db-query-shape`, off `main` at the merged scope-injection work.
Docs first (this PRD plus the design doc), then the generator, then the call-site
rewrite, then the ADR 0016 amendment and the doc sweep. One PR to trunk at the
end. Compatibility is not a goal, so the old shape is deleted in the same slice
rather than kept beside the new one.

## 7. Decisions taken in review (2026-12-11)

- **The accessor is a field, not a method**: `db.Notes.All()`, because that is the
  shape asked for, and a field costs one generated line per model. Nil is
  prevented by making the generated constructor the only way to build the handle.
- **The name comes from the declared table name.** Human sign-off.
- **`Table[M]()` goes.** Human sign-off. The old shape is not kept beside the new
  one.
- **The handle type lives in `gen/appdb/`**, fixed, with no `-db-out` flag.
  Human sign-off 2026-12-11. Why fixed: design doc 5.3.
- **`Table()`/`Query()` escape hatches go internal.** Human sign-off 2026-12-11.
  `Table[M]` and `Query[M]` stop being exported; `data.Scoped[M]` is the only
  exported binder.


## 8. Open questions for review

None. Both questions from rev 1 are answered in section 7.
