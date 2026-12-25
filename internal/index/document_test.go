package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

func TestReadFromSearchHit(t *testing.T) {
	db, root := testDB(t)
	lines := make([]unit, 258)
	for i := range lines {
		lines[i] = unit{fmt.Sprintf("第 %d 行", i+1), fmt.Sprintf("正文%d", i+1)}
	}
	id := put(t, db, root, "工作报告.txt", lines...)
	query := func(text string) Hit {
		t.Helper()
		hits, _, err := Search(t.Context(), db, Query{Text: text})
		if err != nil || len(hits) != 1 || hits[0].FileID != id {
			t.Fatalf("%s: hits=%v err=%v", text, hits, err)
		}
		return hits[0]
	}
	if name := query("工作报告"); name.Cursor != "" {
		t.Fatal(name)
	}
	hit := query("正文256")
	if hit.Cursor == "" {
		t.Fatal("missing cursor")
	}
	cli, err := json.Marshal(hit)
	if err != nil || strings.Contains(string(cli), "FileID") || strings.Contains(string(cli), "Cursor") {
		t.Fatal(string(cli), err)
	}
	first, err := ReadDocument(t.Context(), db, id, "", 0, filetype.Default())
	if err != nil || len(first.Passages) != 20 || first.Passages[0].Text != "正文1" || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	// Row 256 is the last item in the first block. Its successor is stored
	// at a different block ID, even when the page stops exactly at this row.
	page, err := ReadDocument(t.Context(), db, id, hit.Cursor, 1, filetype.Default())
	if err != nil || len(page.Passages) != 1 || page.Passages[0] != (Passage{"第 256 行", "正文256"}) || page.NextCursor == "" {
		t.Fatal(page, err)
	}
	tail, err := ReadDocument(t.Context(), db, id, page.NextCursor, 2, filetype.Default())
	if err != nil || len(tail.Passages) != 2 || tail.Passages[0].Text != "正文257" || tail.Passages[1].Text != "正文258" || tail.NextCursor != "" {
		t.Fatal(tail, err)
	}
}

func TestReadLongPassage(t *testing.T) {
	db, root := testDB(t)
	text := strings.Repeat("中☀🙂a", 4200)
	id := put(t, db, root, "报告.pdf", unit{"第 1 页", text}, unit{"第 2 页", "结束"})
	cursor := ""
	var result strings.Builder
	for i := range 3 {
		page, err := ReadDocument(t.Context(), db, id, cursor, 20, filetype.Default())
		if err != nil {
			t.Fatal(err)
		}
		length := 0
		for _, p := range page.Passages {
			if !utf8.ValidString(p.Text) {
				t.Fatal("split UTF-8 character")
			}
			length += utf8.RuneCountInString(p.Text)
			result.WriteString(p.Text)
		}
		if length > 8000 || (page.NextCursor == "") != (i == 2) {
			t.Fatal(i, length, page.NextCursor)
		}
		cursor = page.NextCursor
	}
	if result.String() != text+"结束" {
		t.Fatal("document text changed across pages")
	}
}

func TestReadDocumentInvalidCursor(t *testing.T) {
	db, root := testDB(t)
	id := put(t, db, root, "a.txt", unit{"1", "合同"})
	other := put(t, db, root, "b.txt", unit{"1", "其他"})
	hits, _, err := Search(t.Context(), db, Query{Text: "合同"})
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	cursor := hits[0].Cursor
	row, _, err := parseCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"bad", "0:0", "0" + cursor, "1:-3", documentCursor(row+1, 0), documentCursor(row, 1), documentCursor(row, len("合同"))} {
		if _, err := ReadDocument(t.Context(), db, id, c, 1, filetype.Default()); !errors.Is(err, errCursor) {
			t.Fatalf("cursor=%q err=%v", c, err)
		}
	}
	if _, err = ReadDocument(t.Context(), db, other, cursor, 1, filetype.Default()); !errors.Is(err, errCursor) {
		t.Fatal(err)
	}
	newID := put(t, db, root, "a.txt", unit{"1", "更新后"})
	if _, err = ReadDocument(t.Context(), db, id, cursor, 1, filetype.Default()); !errors.Is(err, ErrDocumentUnavailable) {
		t.Fatal(err)
	}
	if _, err = ReadDocument(t.Context(), db, newID, cursor, 1, filetype.Default()); !errors.Is(err, errCursor) {
		t.Fatal(err)
	}
	for _, n := range []int{-1, 21} {
		if _, err := ReadDocument(t.Context(), db, newID, "", n, filetype.Default()); err == nil {
			t.Fatal("unexpectedly accepted limit", n)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = ReadDocument(ctx, db, newID, "", 1, filetype.Default()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
