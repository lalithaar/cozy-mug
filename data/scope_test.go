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
	if err := sc.Table[Widget]().Create(a); err != nil {
		t.Fatalf("create a: %v", err)
	}
	if err := sc.Table[Widget]().Create(b); err != nil {
		t.Fatalf("create b: %v", err)
	}

	got, err := sc.Table[Widget]().FindOrFail(b.ID)
	if err != nil || got.Name != "b" {
		t.Fatalf("FindOrFail = %+v, %v", got, err)
	}
	if _, err := sc.Table[Widget]().FindOrFail(999); !errors.As(err, new(*core.HTTPError)) {
		t.Fatalf("FindOrFail missing = %v, want HTTPError", err)
	}

	names, err := sc.Table[Widget]().OrderBy(wc.ID.Asc()).All()
	if err != nil || len(names) != 2 || names[0].Name != "a" {
		t.Fatalf("All = %+v, %v", names, err)
	}

	onlyA, err := sc.Table[Widget]().Where(wc.Name.Eq("a")).One()
	if err != nil || onlyA.ID != a.ID {
		t.Fatalf("Where.One = %+v, %v", onlyA, err)
	}

	n, err := sc.Table[Widget]().Where(wc.Name.Eq("a")).Count()
	if err != nil || n != 1 {
		t.Fatalf("Count = %d, %v", n, err)
	}

	a.Name = "renamed"
	if err := sc.Table[Widget]().Save(a); err != nil {
		t.Fatalf("save update: %v", err)
	}
	if err := sc.Table[Widget]().DeleteBy(a.ID); err != nil {
		t.Fatalf("delete by: %v", err)
	}
	if ok, _ := sc.Table[Widget]().Exists(wc.ID.Eq(a.ID)); ok {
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
	if err := db.Table[Widget]().Create(context.Background(), &Widget{Name: "x"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := db.With(ctx).Table[Widget]().All(); err == nil {
		t.Fatal("expected canceled context to abort the query")
	}
}
