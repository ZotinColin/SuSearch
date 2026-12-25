package catalog

import (
	"context"
	"encoding/json"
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
		RunWorker()
		return
	}
	os.Exit(m.Run())
}

func testService(t *testing.T, watch bool) (*Service, string) {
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
	s := New(ctx, db, dbPath)
	t.Cleanup(func() {
		cancel()
		if watch {
			select {
			case <-s.stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("service did not stop")
			}
		} else {
			s.Close()
		}
	})
	if watch {
		go s.Run()
	}
	return s, roots[0]
}

func writeDoc(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func runIndex(t *testing.T, s *Service, kind string, changed ...string) RunStats {
	t.Helper()
	files := map[string]bool{}
	for _, p := range changed {
		files[p] = true
	}
	if err := s.syncOnce(kind, files); err != nil {
		t.Fatal(err)
	}
	return s.runs[0]
}

func checkContent(t *testing.T, s *Service, q string, want int) {
	t.Helper()
	hits, _, err := s.Search(t.Context(), index.Query{Text: q, Scope: "content"})
	if err != nil || len(hits) != want {
		t.Fatalf("query %q returned %+v, %v; want %d results", q, hits, err, want)
	}
}

func TestSyncOnceAndSearchReport(t *testing.T) {
	s, root := testService(t, false)
	writeDoc(t, filepath.Join(root, "验收.txt"), "验收正文")
	if err := s.SyncOnce("index"); err != nil {
		t.Fatal(err)
	}
	checkContent(t, s, "验收正文", 1)
	canceled, cancel := context.WithCancel(s.Context())
	cancel()
	_, _, _ = s.Search(canceled, index.Query{Text: "验收正文"})
	report := s.Report()
	queries := report["queries"].([]queryStats)
	if len(queries) != 1 || queries[0].Scope != "content" || queries[0].Results != 1 {
		t.Fatal(queries)
	}
	runs := report["watcher"].(map[string]any)["recent_runs"].([]RunStats)
	if len(runs) != 1 || runs[0].Processed != 1 || runs[0].Action != "index" {
		t.Fatal(runs)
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
	stats := s.Report()["index"].(map[string]any)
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
	st := s.Snapshot()
	if run.Processed != 3 || run.WorkerStarts != 1 || st.Total != 3 || st.Pending != 0 || st.Issues != 2 ||
		st.States["ready"] != 1 || st.States["error"] != 1 || st.States["empty"] != 1 {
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
	items, err := s.Issues(0, 10)
	if err != nil || len(items) != 1 || items[0].Path != empty || items[0].State != "empty" {
		t.Fatal(items, err)
	}
	if run := runIndex(t, s, "all"); run.Processed != 1 || s.Snapshot().Issues != 0 {
		t.Fatal(run, s.Snapshot())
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
	if s.Snapshot().Message == "" {
		t.Fatal("missing offline warning")
	}
	runIndex(t, s, "change", p)
	checkContent(t, s, "待验收", 1)
	run := runIndex(t, s, "all")
	if run.Processed != 0 || s.Snapshot().States["partial"] != 1 {
		t.Fatalf("offline retry lost the existing index: %+v %+v", run, s.Snapshot())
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
	if s.Snapshot().Total != 0 {
		t.Fatal(s.Snapshot())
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
	before := s.Snapshot()
	if run.Processed != 401 || run.WorkerStarts != 2 || before.States["ready"] != 401 || before.Pending != 0 {
		t.Fatal(run, before)
	}
	if err := os.Rename(dir, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	run = runIndex(t, s, "change", dir)
	if run.Full || s.Snapshot().Total != 1 {
		t.Fatal(run, s.Snapshot())
	}
	checkContent(t, s, "分批入库", 0)
	checkContent(t, s, "保留备份", 1)

	renamed := filepath.Join(root, "资料备份.md")
	if err := os.Rename(peer, renamed); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "change", peer, renamed)
	after := s.Snapshot()
	if after.Total != 1 || after.Formats["md"] != 1 || after.Formats["txt"] != 0 || before.States["ready"] != 401 {
		t.Fatal(before, after)
	}
}

func TestServiceDirectoryNotifications(t *testing.T) {
	s, root := testService(t, false)
	other := t.TempDir()
	if err := index.Add(s.db, other); err != nil {
		t.Fatal(err)
	}
	peer := filepath.Join(root, "资料备份.txt")
	writeDoc(t, peer, "保留备份")
	runIndex(t, s, "add")

	// These files have no notification. An unrelated directory event must
	// not discover them, even if one is under the same indexed root.
	writeDoc(t, filepath.Join(other, "其他.txt"), "未通知")
	writeDoc(t, filepath.Join(root, "同级.txt"), "未通知")
	dir := filepath.Join(root, "资料")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if run := runIndex(t, s, "change", dir); run.Full || run.Processed != 0 || s.Snapshot().Total != 1 {
		t.Fatal(run, s.Snapshot())
	}

	child := filepath.Join(dir, "归档")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(child, "订单.txt")
	writeDoc(t, p, "初稿")
	runIndex(t, s, "change", dir)
	checkContent(t, s, "初稿", 1)
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	writeDoc(t, p, "终稿")
	if err = os.Chtimes(p, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	writeDoc(t, peer, "新的备份")
	if run := runIndex(t, s, "change", dir, child, p, peer); run.Full || run.Processed != 2 {
		t.Fatal(run)
	}
	checkContent(t, s, "初稿", 0)
	checkContent(t, s, "终稿", 1)
	checkContent(t, s, "新的备份", 1)

	if err = os.Remove(p); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "change", dir)
	checkContent(t, s, "终稿", 0)
	checkContent(t, s, "新的备份", 1)
	checkContent(t, s, "未通知", 0)
}

func TestServiceDirectoryRename(t *testing.T) {
	s, root := testService(t, false)
	from, to := filepath.Join(root, "合同"), filepath.Join(root, "存档")
	if err := os.Mkdir(from, 0700); err != nil {
		t.Fatal(err)
	}
	writeDoc(t, filepath.Join(from, "报价.txt"), "验收文件")
	runIndex(t, s, "add")
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	// The directory became unavailable between classification and walking.
	if err := s.scan(root, from, "change", nil); err != nil || s.Snapshot().Message == "" {
		t.Fatal(err, s.Snapshot())
	}
	checkContent(t, s, "验收文件", 1)
	if run := runIndex(t, s, "change", from, to); run.Full || run.Processed != 1 || s.Snapshot().Total != 1 {
		t.Fatal(run, s.Snapshot())
	}
	var path string
	if err := s.db.QueryRow("SELECT path FROM files WHERE root=?", root).Scan(&path); err != nil || path != filepath.Join(to, "报价.txt") {
		t.Fatal(path, err)
	}
	checkContent(t, s, "验收文件", 1)
}

func TestServiceListenerReconnect(t *testing.T) {
	s, root := testService(t, false)
	offline := root + "-offline"
	healthy, failed := make(chan struct{}), make(chan struct{})
	close(failed)
	s.listeners[root] = listener{func() { close(healthy) }, healthy}
	s.listeners[offline] = listener{func() {}, failed}
	if st := s.Snapshot(); st.Failed != 1 || st.Watching != 1 {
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

func TestServiceRequestBackpressure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := New(ctx, nil, "")
	for range cap(s.commands) {
		if !s.Request("add", "queued") {
			t.Fatal("request refused before queue was full")
		}
	}
	accepted := make(chan bool, 1)
	go func() { accepted <- s.Request("add", "overflow") }()
	select {
	case ok := <-accepted:
		if ok {
			t.Fatal("overflow request reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("full queue blocked the calling thread")
	}
	cancel()
	<-s.commands
	if s.Request("remove", "queued") {
		t.Fatal("accepted a request after cancellation")
	}
	s.Run()
	s.Wait()
	if len(s.commands) != cap(s.commands)-1 {
		t.Fatal("started processing queued requests after cancellation")
	}
}

func TestServiceAddScansOnlyNewRoots(t *testing.T) {
	s, root := testService(t, false)
	runIndex(t, s, "add")
	writeDoc(t, filepath.Join(root, "尚未通知.txt"), "原目录")
	next := t.TempDir()
	writeDoc(t, filepath.Join(next, "新增.txt"), "新增目录")
	if err := index.Add(s.db, next); err != nil {
		t.Fatal(err)
	}
	if run := runIndex(t, s, "add"); run.Full || run.Processed != 1 || s.Snapshot().Total != 1 {
		t.Fatal(run, s.Snapshot())
	}
	checkContent(t, s, "新增目录", 1)
	runIndex(t, s, "refresh")
	checkContent(t, s, "原目录", 1)
}

func TestServiceRootRequestsDuringQueries(t *testing.T) {
	s, original := testService(t, true)
	waitStatus(t, s, func(st Status) bool { return st.Revision > 0 })
	var roots []string
	for i := range 5 {
		dir := t.TempDir()
		writeDoc(t, filepath.Join(dir, strconv.Itoa(i)+".txt"), "连续添加")
		roots = append(roots, dir)
	}
	for _, root := range roots {
		if !s.Request("add", root) {
			t.Fatal("add refused")
		}
	}
	for range 5 {
		st := s.Snapshot()
		if _, _, err := s.Search(t.Context(), index.Query{Text: "连续添加"}); err != nil {
			t.Fatal(err)
		}
		if _, err := json.Marshal([]any{st, s.Report()}); err != nil {
			t.Fatal(err)
		}
	}
	st := waitStatus(t, s, func(st Status) bool { return st.States["ready"] == len(roots) })
	checkContent(t, s, "连续添加", len(roots))
	target := st.Roots[0]
	if target == original {
		target = st.Roots[1]
	}
	if !s.Request("remove", target) {
		t.Fatal("remove refused")
	}
	waitStatus(t, s, func(st Status) bool { return st.Total == len(roots)-1 })
	checkContent(t, s, "连续添加", len(roots)-1)
}

func TestServiceCancelRemoval(t *testing.T) {
	s, root := testService(t, false)
	ctx, cancel := context.WithCancel(s.ctx)
	s.ctx = ctx
	go s.Run()
	defer func() {
		cancel()
		s.Wait()
	}()
	waitStatus(t, s, func(st Status) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return st.Revision > 0 && s.current == nil
	})
	// Hold the only connection. UI snapshots should still be available,
	// and shutting down must interrupt the removal without a DB round trip.
	s.db.SetMaxOpenConns(1)
	conn, err := s.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !s.Request("remove", root) {
		t.Fatal("remove refused")
	}
	waitStatus(t, s, func(st Status) bool { return st.Removing })
	cancel()
	select {
	case <-s.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("removal blocked shutdown")
	}
	if st := s.Snapshot(); st.Removing || len(st.Roots) != 1 || st.Watching+st.Failed != 0 {
		t.Fatal(st)
	}
}

func waitStatus(t *testing.T, s *Service, done func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		st := s.Snapshot()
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
	waitStatus(t, s, func(st Status) bool { return st.Revision > 0 })
	p := filepath.Join(root, "报价.txt")
	writeDoc(t, p, "初稿")
	// Inject notifications directly so the worker and debounce loop are
	// exercised on platforms without ReadDirectoryChangesW as well.
	s.notify(p)
	before := waitStatus(t, s, func(st Status) bool { return st.States["ready"] == 1 })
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
	waitStatus(t, s, func(st Status) bool {
		return st.Revision > before.Revision && st.Pending == 0 && st.States["ready"] == 1
	})
	checkContent(t, s, "终稿", 1)
	checkContent(t, s, "初稿", 0)

	s.Request("pause", "")
	waitStatus(t, s, func(st Status) bool { return st.Paused })
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	s.notify(p)
	checkContent(t, s, "终稿", 1)
	s.Request("pause", "")
	waitStatus(t, s, func(st Status) bool { return !st.Paused && st.Total == 0 })
	checkContent(t, s, "终稿", 0)
}
