package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/wlyzqm/SuSearch/internal/index"
)

// Exercise the same executable, pipes and parser process as the desktop app.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--worker" {
		runWorker()
		return
	}
	os.Exit(m.Run())
}

func testService(t *testing.T, watch bool) (*service, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "SuSearchData", "search.db")
	db, err := index.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	root := filepath.Join(dir, "合同")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := index.Add(db, root); err != nil {
		t.Fatal(err)
	}
	roots, err := index.Roots(db)
	if err != nil || len(roots) != 1 {
		t.Fatal(roots, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	s := newService(ctx, db, dbPath)
	t.Cleanup(func() {
		cancel()
		if watch {
			select {
			case <-s.stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("service did not stop")
			}
		} else {
			s.worker.stop()
		}
	})
	if watch {
		go s.loop()
	}
	return s, roots[0]
}

func writeDoc(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func runIndex(t *testing.T, s *service, kind string, changed ...string) runStats {
	t.Helper()
	files := map[string]bool{}
	for _, p := range changed {
		files[p] = true
	}
	if err := s.sync(kind, files); err != nil {
		t.Fatal(err)
	}
	for {
		more, err := s.batch()
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	s.finish()
	return s.runs[0]
}

func checkContent(t *testing.T, s *service, q string, want int) {
	t.Helper()
	hits, _, err := index.Search(t.Context(), s.db, index.Query{Text: q, Scope: "content"})
	if err != nil || len(hits) != want {
		t.Fatalf("query %q returned %+v, %v; want %d results", q, hits, err, want)
	}
}

func TestPDFRefreshOnceOnReachableRoot(t *testing.T) {
	s, root := testService(t, false)
	writeDoc(t, filepath.Join(root, "中文.txt"), "原始正文")
	writeDoc(t, filepath.Join(root, "中文.pdf"), "invalid")
	runIndex(t, s, "add")
	// Simulate an old index whose PDF parse succeeded with garbled text.
	if _, err := s.db.Exec("DELETE FROM pdf_refresh; UPDATE files SET state='ready' WHERE ext='pdf'"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(root, root+"-offline"); err != nil {
		t.Fatal(err)
	}
	if run := runIndex(t, s, "refresh"); run.Processed != 0 {
		t.Fatal(run)
	}
	if err := os.Rename(root+"-offline", root); err != nil {
		t.Fatal(err)
	}
	if run := runIndex(t, s, "refresh"); run.Processed != 1 || run.ByType["pdf"].Files != 1 {
		t.Fatal(run)
	}
	if run := runIndex(t, s, "refresh"); run.Processed != 0 {
		t.Fatal(run)
	}
	checkContent(t, s, "原始正文", 1)
	stats := s.report()["index"].(map[string]any)
	if size, ok := stats["avg_kib_per_file"].(float64); !ok || size <= 0 {
		t.Fatal(stats)
	}
}

func TestServiceIndexRetry(t *testing.T) {
	s, root := testService(t, false)
	bad := filepath.Join(root, "损坏.txt")
	empty := filepath.Join(root, "空白.md")
	writeDoc(t, filepath.Join(root, "订单.csv"), "客户,编号\n公司A,SH1001")
	writeDoc(t, bad, "\x00FAIL")
	writeDoc(t, empty, "   ")
	writeDoc(t, filepath.Join(root, "~$订单.docx"), "ignored")
	writeDoc(t, filepath.Join(root, "程序.exe"), "ignored")

	run := runIndex(t, s, "add")
	st := s.snapshot()
	if run.Processed != 3 || run.WorkerStarts != 1 || st.total != 3 || st.pending != 0 || st.issues != 2 ||
		st.states["ready"] != 1 || st.states["error"] != 1 || st.states["empty"] != 1 {
		t.Fatal(st, run)
	}
	checkContent(t, s, "SH1001", 1)
	for path, body := range map[string]string{bad: "FIXED", empty: "YES"} {
		old, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		writeDoc(t, path, body)
		if err := os.Chtimes(path, old.ModTime(), old.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	if run := runIndex(t, s, "refresh"); run.Processed != 0 {
		t.Fatal(run)
	}
	if run := runIndex(t, s, "failed"); run.Processed != 1 {
		t.Fatal(run)
	}
	checkContent(t, s, "FIXED", 1)
	items, err := s.issues(0, 10)
	if err != nil || len(items) != 1 || items[0].Path != empty || items[0].State != "empty" {
		t.Fatal(items, err)
	}
	if run := runIndex(t, s, "all"); run.Processed != 1 || s.snapshot().issues != 0 {
		t.Fatal(run, s.snapshot())
	}
	checkContent(t, s, "YES", 1)
}

func TestServiceOfflineAndDelete(t *testing.T) {
	s, root := testService(t, false)
	p := filepath.Join(root, "正文.txt")
	writeDoc(t, p, "待验收")
	runIndex(t, s, "add")
	// Simulate a document where only a subset of pages could be read.
	if _, err := s.db.Exec("UPDATE files SET state='partial' WHERE path=?", p); err != nil {
		t.Fatal(err)
	}
	offline := root + "-offline"
	if err := os.Rename(root, offline); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "refresh")
	if s.snapshot().message == "" {
		t.Fatal("missing offline warning")
	}
	runIndex(t, s, "change", p)
	checkContent(t, s, "待验收", 1)
	run := runIndex(t, s, "all")
	if run.Processed != 0 || s.snapshot().states["partial"] != 1 {
		t.Fatalf("offline retry lost the existing index: %+v %+v", run, s.snapshot())
	}
	checkContent(t, s, "待验收", 1)
	if err := os.Rename(offline, root); err != nil {
		t.Fatal(err)
	}
	writeDoc(t, p, "验收完成")
	runIndex(t, s, "refresh")
	checkContent(t, s, "验收完成", 1)
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "change", p)
	if s.snapshot().total != 0 {
		t.Fatal(s.snapshot())
	}
	checkContent(t, s, "验收完成", 0)
}

func TestServiceScanBatches(t *testing.T) {
	s, root := testService(t, false)
	dir := filepath.Join(root, "资料")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 400 {
		writeDoc(t, filepath.Join(dir, strconv.Itoa(i)+".txt"), "分批入库")
	}
	peer := filepath.Join(root, "资料备份.txt")
	writeDoc(t, peer, "保留备份")
	run := runIndex(t, s, "add")
	before := s.snapshot()
	if run.Processed != 401 || run.WorkerStarts != 2 || before.states["ready"] != 401 || before.pending != 0 {
		t.Fatal(run, before)
	}
	if err := os.Rename(dir, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	run = runIndex(t, s, "change", dir)
	if run.Full || s.snapshot().total != 1 {
		t.Fatal(run, s.snapshot())
	}
	checkContent(t, s, "分批入库", 0)
	checkContent(t, s, "保留备份", 1)

	renamed := filepath.Join(root, "资料备份.md")
	if err := os.Rename(peer, renamed); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "change", peer, renamed)
	after := s.snapshot()
	if after.total != 1 || after.formats["md"] != 1 || after.formats["txt"] != 0 || before.states["ready"] != 401 {
		t.Fatal(before, after)
	}
}

func TestServiceListenerReconnect(t *testing.T) {
	s, root := testService(t, false)
	offline := root + "-offline"
	healthy, failed := make(chan struct{}), make(chan struct{})
	close(failed)
	s.listeners[root] = listener{func() { close(healthy) }, healthy}
	s.listeners[offline] = listener{func() {}, failed}
	if st := s.snapshot(); st.failed != 1 || st.watching != 1 {
		t.Fatal(st)
	}
	s.listen([]string{root, offline})
	if s.listeners[root].done != healthy || s.listeners[offline].done == failed {
		t.Fatal("reconnection should only replace a failed listener")
	}
	s.listen(nil)
	if s.listeners[root].done != nil || len(s.listeners) != 0 {
		t.Fatal(s.listeners)
	}
}

func waitStatus(t *testing.T, s *service, done func(status) bool) status {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		st := s.snapshot()
		if done(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for service: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServiceWatchAtomicSave(t *testing.T) {
	s, root := testService(t, true)
	waitStatus(t, s, func(st status) bool { return st.revision > 0 })
	p := filepath.Join(root, "报价.txt")
	writeDoc(t, p, "初稿")
	// Inject notifications directly so the worker and debounce loop are
	// exercised on platforms without ReadDirectoryChangesW as well.
	s.notify(p)
	before := waitStatus(t, s, func(st status) bool { return st.states["ready"] == 1 })
	checkContent(t, s, "初稿", 1)

	old, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(root, "writing.tmp")
	writeDoc(t, tmp, "终稿")
	if err := os.Chtimes(tmp, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	s.notify(tmp)
	s.notify(p)
	waitStatus(t, s, func(st status) bool {
		return st.revision > before.revision && st.pending == 0 && st.states["ready"] == 1
	})
	checkContent(t, s, "终稿", 1)
	checkContent(t, s, "初稿", 0)

	s.request("pause", "")
	waitStatus(t, s, func(st status) bool { return st.paused })
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	s.notify(p)
	checkContent(t, s, "终稿", 1)
	s.request("pause", "")
	waitStatus(t, s, func(st status) bool { return !st.paused && st.total == 0 })
	checkContent(t, s, "终稿", 0)
}
