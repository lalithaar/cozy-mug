package data

import "context"

// Scope binds a *DB to one request's context so handlers can run data calls
// without threading ctx through every argument:
//
//	notes, err := data.Scoped[Note](db.With(c.R.Context())).OrderBy(NoteCols.ID.Asc()).All()
//
// It is the explicit request-scope primitive: the context is captured once (from
// the live request) and carried by the scoped table/query, so cancellation and
// deadlines reach every statement. Create one per request; never store it in a
// package-level variable. An app usually gets its scope from the generated
// handle instead: db := appdb.With(appDB, c.R.Context()).
type Scope struct {
	db  *DB
	ctx context.Context
}

// With binds db to ctx and returns a request scope. ctx should be the live
// request context (c.R.Context()); it is never nil (context.Background is used
// if a nil slips in).
func (db *DB) With(ctx context.Context) *Scope {
	if ctx == nil {
		ctx = context.Background()
	}
	return &Scope{db: db, ctx: ctx}
}

// DB returns the underlying handle (e.g. for migrations or raw Conn access).
func (s *Scope) DB() *DB { return s.db }

// Context returns the bound request context.
func (s *Scope) Context() context.Context { return s.ctx }

// Scoped binds model M to s and returns its context-bound table. It is the only
// exported way to bind a model; the generated handle (db.Notes) is a field of
// this type (docs/specs/20261211-design-db-accessor.md).
func Scoped[M any](s *Scope) *ScopedTable[M] {
	return &ScopedTable[M]{t: s.db.table[M](), s: s}
}

// Tx runs fn in a transaction bound to the scope's context.
func (s *Scope) Tx(fn func(*Tx) error) error { return s.db.Tx(s.ctx, fn) }

// ScopedTable is a model's table with its context already bound. Every method is
// the ctx-taking core API with the ctx argument dropped. Generated handles hold
// one of these per model (db.Notes, db.NoteTags).
type ScopedTable[M any] struct {
	t *table[M]
	s *Scope
}

func (t *ScopedTable[M]) Where(preds ...Predicate) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: t.t.Where(preds...), s: t.s}
}

func (t *ScopedTable[M]) OrderBy(sorts ...Sort) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: t.t.OrderBy(sorts...), s: t.s}
}

func (t *ScopedTable[M]) all() *query[M] { return &query[M]{t: t.t, limit: -1} }

func (t *ScopedTable[M]) All() ([]M, error)                { return t.all().All(t.s.ctx) }
func (t *ScopedTable[M]) One() (M, error)                  { return t.all().One(t.s.ctx) }
func (t *ScopedTable[M]) Count() (int64, error)            { return t.t.Count(t.s.ctx) }
func (t *ScopedTable[M]) Find(id any) (M, error)           { return t.t.Find(t.s.ctx, id) }
func (t *ScopedTable[M]) FindOrFail(id any) (M, error)     { return t.t.FindOrFail(t.s.ctx, id) }
func (t *ScopedTable[M]) FindBy(col Col, v any) (M, error) { return t.t.FindBy(t.s.ctx, col, v) }
func (t *ScopedTable[M]) First() (M, error)                { return t.t.First(t.s.ctx) }
func (t *ScopedTable[M]) Last() (M, error)                 { return t.t.Last(t.s.ctx) }
func (t *ScopedTable[M]) Exists(preds ...Predicate) (bool, error) {
	return t.t.Exists(t.s.ctx, preds...)
}
func (t *ScopedTable[M]) Create(m *M) error     { return t.t.Create(t.s.ctx, m) }
func (t *ScopedTable[M]) Update(m *M) error     { return t.t.Update(t.s.ctx, m) }
func (t *ScopedTable[M]) Save(m *M) error       { return t.t.Save(t.s.ctx, m) }
func (t *ScopedTable[M]) Delete(m *M) error     { return t.t.Delete(t.s.ctx, m) }
func (t *ScopedTable[M]) DeleteBy(id any) error { return t.t.DeleteBy(t.s.ctx, id) }
func (t *ScopedTable[M]) Page(page, per int) ([]M, int64, error) {
	return t.all().Page(t.s.ctx, page, per)
}

// ScopedQuery is a query[M] with its context already bound.
type ScopedQuery[M any] struct {
	q *query[M]
	s *Scope
}

func (q *ScopedQuery[M]) Where(preds ...Predicate) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: q.q.Where(preds...), s: q.s}
}
func (q *ScopedQuery[M]) OrderBy(sorts ...Sort) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: q.q.OrderBy(sorts...), s: q.s}
}
func (q *ScopedQuery[M]) Limit(n int) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: q.q.Limit(n), s: q.s}
}
func (q *ScopedQuery[M]) Offset(n int) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: q.q.Offset(n), s: q.s}
}
func (q *ScopedQuery[M]) With(rels ...Rel) *ScopedQuery[M] {
	return &ScopedQuery[M]{q: q.q.With(rels...), s: q.s}
}
func (q *ScopedQuery[M]) All() ([]M, error)     { return q.q.All(q.s.ctx) }
func (q *ScopedQuery[M]) One() (M, error)       { return q.q.One(q.s.ctx) }
func (q *ScopedQuery[M]) Count() (int64, error) { return q.q.Count(q.s.ctx) }
func (q *ScopedQuery[M]) Page(page, per int) ([]M, int64, error) {
	return q.q.Page(q.s.ctx, page, per)
}
