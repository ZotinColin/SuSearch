package index

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestRemoveRootAtomic(t *testing.T) {
	db, root := testDB(t)
	put(t, db, root, "报价.txt", unit{"1", "验收文档"})
	// More than one file-ID batch, including documents still in the queue.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reg, err := PrepareRegister(tx)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 130 {
		if _, err = reg.Register(root, filepath.Join(root, fmt.Sprintf("%d.txt", i)), 1, 1, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = RemoveRoot(ctx, db, root); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// Fail the final statement, after both FTS indexes and the file batches.
	if _, err = db.Exec("CREATE TRIGGER fail_remove BEFORE DELETE ON roots BEGIN SELECT RAISE(ABORT,'rollback'); END"); err != nil {
		t.Fatal(err)
	}
	if err = RemoveRoot(t.Context(), db, root); err == nil {
		t.Fatal("expected deletion to fail")
	}
	if _, err = db.Exec("DROP TRIGGER fail_remove"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM files").Scan(&n); err != nil || n != 131 {
		t.Fatal(n, err)
	}
	for _, word := range []string{"报价", "验收文档"} {
		if hits, _, err := Search(t.Context(), db, Query{Text: word}); err != nil || len(hits) != 1 {
			t.Fatal(word, hits, err)
		}
	}
	if err = RemoveRoot(t.Context(), db, root); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT (SELECT count(*) FROM files)+(SELECT count(*) FROM blocks)+(SELECT count(*) FROM names)+(SELECT count(*) FROM terms)+(SELECT count(*) FROM roots)").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if err = Add(db, root); err != nil {
		t.Fatal(err)
	}
	put(t, db, root, "新建.txt", unit{"1", "验收文档"})
	if hits, _, err := Search(t.Context(), db, Query{Text: "验收文档"}); err != nil || len(hits) != 1 || filepath.Base(hits[0].Path) != "新建.txt" {
		t.Fatal(hits, err)
	}
}
