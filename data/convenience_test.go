package data_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lalithaar/cozy-mug/core"
	"github.com/lalithaar/cozy-mug/data"
)

type Widget struct {
	data.Model `db:"widgets"`
	ID         int64  `db:"id auto"`
	Name       string `db:"name"`
	Version    int64  `db:"version"`
}

var wc = struct {
	ID, Name, Version data.Col
}{
	ID:      data.C[Widget]("id"),
	Name:    data.C[Widget]("name"),
	Version: data.C[Widget]("version"),
}

func widgetDB(t *testing.T) *data.DB {
	t.Helper()
	db := testDB(t)
	stmts, err := data.SchemaSQLFor(db, &Widget{})
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	for _, s := range stmts {
		if _, err := db.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("schema exec: %v", err)
		}
	}
	return db
}

func TestFindHelpers(t *testing.T) {
	ctx := context.Background()
	db := widgetDB(t)

	a := &Widget{Name: "a"}
	b := &Widget{Name: "b"}
	if err := data.Scoped[Widget](db.With(ctx)).Create(a); err != nil {
		t.Fatalf("create a: %v", err)
	}
	if err := data.Scoped[Widget](db.With(ctx)).Create(b); err != nil {
		t.Fatalf("create b: %v", err)
	}

	got, err := data.Scoped[Widget](db.With(ctx)).Find(b.ID)
	if err != nil || got.Name != "b" {
		t.Fatalf("Find = %+v, %v", got, err)
	}
	if _, err := data.Scoped[Widget](db.With(ctx)).FindOrFail(999); !errors.As(err, new(*core.HTTPError)) {
		t.Fatalf("FindOrFail missing = %v, want HTTPError", err)
	}

	first, err := data.Scoped[Widget](db.With(ctx)).First()
	if err != nil || first.Name != "a" {
		t.Fatalf("First = %+v, %v", first, err)
	}
	last, err := data.Scoped[Widget](db.With(ctx)).Last()
	if err != nil || last.Name != "b" {
		t.Fatalf("Last = %+v, %v", last, err)
	}

	byName, err := data.Scoped[Widget](db.With(ctx)).FindBy(wc.Name, "a")
	if err != nil || byName.ID != a.ID {
		t.Fatalf("FindBy = %+v, %v", byName, err)
	}

	ok, err := data.Scoped[Widget](db.With(ctx)).Exists(wc.Name.Eq("b"))
	if err != nil || !ok {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	ok, err = data.Scoped[Widget](db.With(ctx)).Exists(wc.Name.Eq("zzz"))
	if err != nil || ok {
		t.Fatalf("Exists missing = %v, %v", ok, err)
	}
}

func TestSaveAndDeleteBy(t *testing.T) {
	ctx := context.Background()
	db := widgetDB(t)
	tbl := data.Scoped[Widget](db.With(ctx))

	w := &Widget{Name: "new"}
	if err := tbl.Save(w); err != nil {
		t.Fatalf("save insert: %v", err)
	}
	if w.ID == 0 || w.Version != 1 {
		t.Fatalf("save insert did not back-fill: %+v", w)
	}

	w.Name = "renamed"
	if err := tbl.Save(w); err != nil {
		t.Fatalf("save update: %v", err)
	}
	got, err := tbl.Find(w.ID)
	if err != nil || got.Name != "renamed" || got.Version != 2 {
		t.Fatalf("after save: %+v, %v", got, err)
	}

	if err := tbl.DeleteBy(w.ID); err != nil {
		t.Fatalf("delete by: %v", err)
	}
	if _, err := tbl.Find(w.ID); err == nil {
		t.Fatal("row still present after DeleteBy")
	}
	if err := tbl.DeleteBy(w.ID); !errors.As(err, new(*core.HTTPError)) {
		t.Fatalf("DeleteBy missing = %v, want HTTPError", err)
	}
}
