package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/filetype"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func toolIndex(t *testing.T) (*catalog.Service, *sql.DB, int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "search.db")
	db, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := index.Add(db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	roots, err := index.Roots(db)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(roots[0], "采购合同.txt")
	if err := os.WriteFile(name, []byte("原件"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	id, err := index.Register(tx, roots[0], name, info.Size(), info.ModTime().UnixNano(), false)
	if err != nil {
		t.Fatal(err)
	}
	state, err := index.Store(tx, id, func(emit func(string, string) error) (string, error) {
		for i := 1; i <= 20; i++ {
			if err := emit(fmt.Sprintf("第 %d 行", i), fmt.Sprintf("合同 条款 %d %s核对编号", i, strings.Repeat("甲", 1000))); err != nil {
				return "", err
			}
		}
		return "", emit("第 21 行", "执行进度")
	})
	if err != nil || state != "ready" {
		t.Fatal(state, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s := catalog.New(t.Context(), db, path)
	t.Cleanup(s.Close)
	if err := s.SyncOnce("index"); err != nil {
		t.Fatal(err)
	}
	// Reading via MCP must still work after the original is unavailable.
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	return s, db, id
}

func TestDocumentToolsHTTP(t *testing.T) {
	s, db, id := toolIndex(t)
	host := httptest.NewServer(tools(s))
	defer host.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "agent-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: host.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 3 {
		t.Fatal(list, err)
	}
	for _, tool := range list.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Fatalf("unexpected annotations for %s", tool.Name)
		}
	}
	type args = map[string]any
	call := func(name string, in args, out any) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError || len(result.Content) == 0 {
			t.Fatalf("unexpected %s result: %+v", name, result)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
		if name == "index_status" && strings.Contains(string(raw), "采购合同") {
			t.Fatal("index_status disclosed a file")
		}
	}
	var status indexStatus
	call("index_status", args{}, &status)
	if status.Total != 1 || status.Ready != 1 || status.Processed != 1 || len(status.EnabledTypes) == 0 {
		t.Fatal(status)
	}

	var results searchPage
	q := args{"query": "name:采购 ext:txt “合同 条款”", "scope": "content"}
	call("search_documents", q, &results)
	if len(results.Hits) != 5 || !results.More || results.NextOffset != 5 {
		t.Fatal(len(results.Hits), results.NextOffset)
	}
	first := results.Hits[0]
	if first.FileID != id || first.Path == "" || first.Location != "第 20 行" || first.Cursor == "" || first.State != "ready" || first.Before == "" || first.After != "执行进度" {
		t.Fatalf("unexpected hit: %v", first)
	}
	q["offset"] = results.NextOffset
	var second searchPage
	call("search_documents", q, &second)
	if len(second.Hits) != 5 || second.Hits[0].Location != "第 15 行" {
		t.Fatal("incorrect offset")
	}
	var page index.DocumentPage
	call("read_document", args{"file_id": id, "cursor": first.Cursor, "limit": 1}, &page)
	if len(page.Passages) != 1 || page.Passages[0].Location != first.Location || !strings.HasSuffix(page.Passages[0].Text, "核对编号") || page.NextCursor == "" {
		t.Fatal("cursor failed")
	}
	call("read_document", args{"file_id": id, "cursor": page.NextCursor}, &page)
	if len(page.Passages) != 1 || page.Passages[0].Text != "执行进度" || page.NextCursor != "" {
		t.Fatal(page)
	}
	call("read_document", args{"file_id": id}, &page)
	if len(page.Passages) != 8 || page.Passages[0].Location != "第 1 行" || page.NextCursor == "" {
		t.Fatal("unexpected default page")
	}

	var large searchPage
	call("search_documents", args{"query": "核对编号", "limit": 20}, &large)
	if len(large.Hits) == 0 || !large.More || large.NextOffset != len(large.Hits) || large.NextOffset >= 20 || !strings.Contains(large.Hits[0].Text, "核对编号") {
		t.Fatal("unexpected response budget or lost match")
	}
	call("search_documents", args{"query": "采购", "scope": "name"}, &results)
	if len(results.Hits) != 1 || results.Hits[0].Cursor != "" || !strings.Contains(results.Hits[0].Preview, "合同 条款") {
		t.Fatal("missing name preview")
	}
	if _, err := db.Exec("UPDATE files SET state='pending' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	call("search_documents", args{"query": "核对编号", "scope": "content"}, &results)
	if len(results.Hits) > 0 {
		t.Fatal("disclosed old pending content")
	}

	for _, selection := range []filetype.Selection{filetype.Select([]string{"md"}), 0} {
		s.SetTypes(selection)
		call("search_documents", args{"query": "采购"}, &results)
		if len(results.Hits) > 0 {
			t.Fatal("disclosed disabled type")
		}
		_, _, err := (documentTools{s}).read(ctx, nil, readArgs{FileID: id})
		if err == nil {
			t.Fatal("read disabled type")
		}
	}
}

func TestToolBoundsAndErrors(t *testing.T) {
	s, db, id := toolIndex(t)
	api := documentTools{s}
	ctx := t.Context()
	for _, arg := range []searchArgs{
		{Query: "　 "}, {Query: strings.Repeat("甲", 513)}, {Query: "a", Scope: "unknown"},
		{Query: "a", Limit: new(0)}, {Query: "a", Limit: new(21)}, {Query: "a", Offset: -1}, {Query: "a", Offset: 1001},
	} {
		if _, _, err := api.search(ctx, nil, arg); err == nil {
			t.Fatal(arg)
		}
	}
	if _, _, err := api.read(ctx, nil, readArgs{FileID: id, Limit: new(21)}); err == nil {
		t.Fatal("oversized page")
	}
	if _, _, err := api.read(ctx, nil, readArgs{FileID: id, Cursor: "expired"}); err == nil {
		t.Fatal("invalid cursor")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := api.search(stopped, nil, searchArgs{Query: "采购"}); err == nil {
		t.Fatal("search ignored cancellation")
	}
	if _, _, err := api.read(stopped, nil, readArgs{FileID: id}); err == nil {
		t.Fatal("read ignored cancellation")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, searchErr := api.search(ctx, nil, searchArgs{Query: "采购"})
	_, _, readErr := api.read(ctx, nil, readArgs{FileID: id})
	for _, err := range []error{searchErr, readErr} {
		if err == nil || strings.Contains(err.Error(), "sql") || strings.Contains(err.Error(), "database") {
			t.Fatal(err)
		}
	}
}
