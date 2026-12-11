package data

import (
	"context"
	"fmt"
	"reflect"

	"github.com/lalithaar/cozy-mug/core"
)

// pkCol returns the primary-key column token for M. descFor has already run
// (Table was constructed), so pk is known to exist for a well-formed model.
func (t *table[M]) pkCol() (Col, error) {
	if t.desc.pk == nil {
		return Col{}, fmt.Errorf("data: %s has no primary key column", t.desc.table)
	}
	return Col{model: t.desc.typ, name: t.desc.pk.name}, nil
}

// Find loads the row whose primary key equals id. A missing row returns a
// core.NotFound error (errors.As-able), so a loader can hand it to c.Error.
func (t *table[M]) Find(ctx context.Context, id any) (M, error) {
	pk, err := t.pkCol()
	if err != nil {
		var zero M
		return zero, err
	}
	return t.Where(pk.Eq(id)).One(ctx)
}

// FindOrFail is Find with an explicit "404 on miss" name, mirroring Rails. It is
// equivalent to Find; both return core.NotFound when no row matches.
func (t *table[M]) FindOrFail(ctx context.Context, id any) (M, error) {
	return t.Find(ctx, id)
}

// FindBy loads the single row whose col equals v. A missing row returns
// core.NotFound; more than one match also returns an error rather than silently
// picking one.
func (t *table[M]) FindBy(ctx context.Context, col Col, v any) (M, error) {
	rows, err := t.Where(col.Eq(v)).Limit(2).All(ctx)
	if err != nil {
		var zero M
		return zero, err
	}
	switch len(rows) {
	case 0:
		var zero M
		return zero, core.NotFound(nil)
	case 1:
		return rows[0], nil
	default:
		var zero M
		return zero, fmt.Errorf("data: %s: FindBy matched more than one row", t.desc.table)
	}
}

// First returns the row with the lowest primary key.
func (t *table[M]) First(ctx context.Context) (M, error) {
	pk, err := t.pkCol()
	if err != nil {
		var zero M
		return zero, err
	}
	return t.OrderBy(pk.Asc()).One(ctx)
}

// Last returns the row with the highest primary key.
func (t *table[M]) Last(ctx context.Context) (M, error) {
	pk, err := t.pkCol()
	if err != nil {
		var zero M
		return zero, err
	}
	return t.OrderBy(pk.Desc()).One(ctx)
}

// Exists reports whether any row matches every predicate.
func (t *table[M]) Exists(ctx context.Context, preds ...Predicate) (bool, error) {
	n, err := t.Where(preds...).Limit(1).Count(ctx)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Save inserts m when its primary key is zero, otherwise updates it. Update
// keeps the whole-row + optimistic-version semantics of 0016.
func (t *table[M]) Save(ctx context.Context, m *M) error {
	if t.desc.pk == nil {
		return fmt.Errorf("data: save: %s has no primary key column", t.desc.table)
	}
	pk := t.desc.columnValue(reflect.ValueOf(m).Elem(), t.desc.pk)
	if isZero(pk) {
		return t.Create(ctx, m)
	}
	return t.Update(ctx, m)
}

// DeleteBy removes the row whose primary key equals id. A missing row returns
// core.NotFound.
func (t *table[M]) DeleteBy(ctx context.Context, id any) error {
	if _, err := t.pkCol(); err != nil {
		return err
	}
	w := newSQLW(t.db.Dialect())
	w.write("DELETE FROM ")
	w.write(t.desc.table)
	w.write(" WHERE ")
	w.write(t.desc.pk.name)
	w.write(" = ")
	w.arg(id)

	res, err := t.db.sql.ExecContext(ctx, w.b.String(), w.args...)
	if err != nil {
		return fmt.Errorf("data: delete: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("data: delete: rows affected: %w", err)
	}
	if n == 0 {
		return core.NotFound(nil)
	}
	return nil
}
