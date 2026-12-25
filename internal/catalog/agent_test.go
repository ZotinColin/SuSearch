package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wlyzqm/SuSearch/internal/filetype"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func TestReadDocumentUsesIndexAndCurrentSelection(t *testing.T) {
	s, root := testService(t, false)
	s.db.SetMaxOpenConns(1)
	path := filepath.Join(root, "资料.txt")
	writeDoc(t, path, "索引正文")
	if err := s.SyncOnce("index"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	hits, _, err := s.Search(t.Context(), index.Query{Text: "正文"})
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	h := hits[0]
	page, err := s.ReadDocument(t.Context(), h.FileID, h.Cursor, 1)
	if err != nil || len(page.Passages) != 1 || page.Passages[0].Text != "索引正文" || page.Path != path || page.State != "ready" {
		t.Fatal(page, err)
	}
	// SetTypes queues a rescan, but this service has no background writer.
	s.SetTypes(filetype.Select([]string{"csv"}))
	if s.EnabledTypes().Enabled("txt") {
		t.Fatal("selection not published")
	}
	for _, c := range []string{"", h.Cursor} {
		p, err := s.ReadDocument(t.Context(), h.FileID, c, 1)
		if !errors.Is(err, index.ErrDocumentUnavailable) || p.Path != "" || len(p.Passages) != 0 {
			t.Fatal(p, err)
		}
	}
}
