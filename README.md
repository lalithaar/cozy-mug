# cozy-mug
_Finally, a full stack framework in Go that just works._

> [!NOTE]
> I am working on polishing the dev experience and documentation, will update the README once the vocabulary is decided. Please feel free to check out the source code in the meantime.

Go gives you excellent primitives and decides nothing. So every project
re-assembles the same wiring by hand: routing, layouts, data access, sessions,
an error page, a request log. **cozy-mug decides that 90% for you** — the
batteries-included feel of Rails or Django, without their weight.

```go
// /routes/notes/id.go
package routes

type NoteView struct {
	Note Note
}

func Get(id int64) NoteView {
	return NoteView{
		Note: db.Notes.FindOrFail(id), // 404 on missing/invalid id
	}
}
```

```go
// CreatedAt, UpdatedAt, and Version (optimistic locking) are auto-handled;
// configure custom timezone via db.Timezone or disable with db.AutoMeta = false.
type Post struct {
	data.Model `db:"posts"`
	ID         int64  `db:"id auto"`
	Title      string `db:"title"`
	AuthorID   int64  `db:"author_id index"`
	Author     *User  `db:"ref:author_id"`
}
```

```go
posts, err := db.Posts.
	With(P.Author).                    // relations load in batches - no N+1
	Where(P.AuthorID.Eq(uid)).
	OrderBy(P.CreatedAt.Desc()).
	Limit(10).
	All()                              // db is bound to the request context
```

## Build from source

Generated glue (`gen/`) is not committed, so a fresh clone generates it first:

```sh
cd examples/notes_app
go generate ./...
go run .
```

Or, from the repo root: `go generate ./examples/notes_app/...`, then
`go build ./...`. The line that does the work is in the app's `main.go`:

```go
//go:generate go run github.com/lalithaar/cozy-mug/cmd/cozy routes --gen routes
```

Run it after you change a route file or a model. The generator copies the app
into `gen/app`, writes the `db` handle into `gen/appdb`, and records a digest of
the source files. `cozy dev` refuses to build when that digest no longer matches,
so stale glue fails loudly instead of serving old handlers.
