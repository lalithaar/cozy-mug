package data_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lalithaar/cozy-mug/core"
	"github.com/lalithaar/cozy-mug/data"
)

func TestScopeCRUD(t *testing.T) {
	db := widgetDB(t)
	sc := db.With(context.Background())

	a := &Widget{Name: "a"}
	b := &Widget{Name: "b"}
	if err := data.Scoped[Widget](sc).Create(a); err != nil {
		t.Fatalf("create a: %v", err)
	}
	if err := data.Scoped[Widget](sc).Create(b); err != nil {
		t.Fatalf("create b: %v", err)
	}

	got, err := data.Scoped[Widget](sc).FindOrFail(b.ID)
	if err != nil || got.Name != "b" {
		t.Fatalf("FindOrFail = %+v, %v", got, err)
	}
	if _, err := data.Scoped[Widget](sc).FindOrFail(999); !errors.As(err, new(*core.HTTPError)) {
		t.Fatalf("FindOrFail missing = %v, want HTTPError", err)
	}

	names, err := data.Scoped[Widget](sc).OrderBy(wc.ID.Asc()).All()
	if err != nil || len(names) != 2 || names[0].Name != "a" {
		t.Fatalf("All = %+v, %v", names, err)
	}

	onlyA, err := data.Scoped[Widget](sc).Where(wc.Name.Eq("a")).One()
	if err != nil || onlyA.ID != a.ID {
		t.Fatalf("Where.One = %+v, %v", onlyA, err)
	}

	n, err := data.Scoped[Widget](sc).Where(wc.Name.Eq("a")).Count()
	if err != nil || n != 1 {
		t.Fatalf("Count = %d, %v", n, err)
	}

	a.Name = "renamed"
	if err := data.Scoped[Widget](sc).Save(a); err != nil {
		t.Fatalf("save update: %v", err)
	}
	if err := data.Scoped[Widget](sc).DeleteBy(a.ID); err != nil {
		t.Fatalf("delete by: %v", err)
	}
	if ok, _ := data.Scoped[Widget](sc).Exists(wc.ID.Eq(a.ID)); ok {
		t.Fatal("row still present after DeleteBy")
	}
}

func TestScopeTxCommits(t *testing.T) {
	db := widgetDB(t)
	sc := db.With(context.Background())

	err := sc.Tx(func(tx *data.Tx) error {
		res, err := data.Exec(context.Background(), tx, "DELETE FROM widgets")
		_ = res
		return err
	})
	if err != nil {
		t.Fatalf("tx: %v", err)
	}
}

func TestScopePropagatesContext(t *testing.T) {
	db := widgetDB(t)
	if err := data.Scoped[Widget](db.With(context.Background())).Create(&Widget{Name: "x"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := data.Scoped[Widget](db.With(ctx)).All(); err == nil {
		t.Fatal("expected canceled context to abort the query")
	}
}
