package main

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wlyzqm/SuSearch/internal/doc"
	"github.com/wlyzqm/SuSearch/internal/index"
)

type action struct{ kind, path string }
type listener struct {
	stop context.CancelFunc
	done <-chan struct{}
}

func (l listener) running() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

type status struct {
	roots                                    []string
	formats, states                          map[string]int
	total, pending, issues, watching, failed int
	scanning, paused                         bool
	revision                                 int64
	message                                  string
	lastDBStage                              string
	lastDBCode                               int
}
type service struct {
	ctx       context.Context
	db        *sql.DB
	path      string
	commands  chan action
	events    chan string
	rescan    chan struct{}
	stopped   chan struct{}
	pid       atomic.Int32
	mu        sync.Mutex
	state     status
	worker    worker
	start     time.Time
	current   *runStats
	runs      []runStats
	queries   []queryStats
	listeners map[string]listener
	priority  int64
}

func newService(ctx context.Context, db *sql.DB, path string) *service {
	return &service{
		ctx: ctx, db: db, path: path, start: time.Now(),
		commands: make(chan action, 12), events: make(chan string, 2048),
		rescan: make(chan struct{}, 1), stopped: make(chan struct{}),
		listeners: make(map[string]listener),
	}
}
func (s *service) snapshot() status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	for _, l := range s.listeners {
		if l.running() {
			st.watching++
		} else {
			st.failed++
		}
	}
	return st
}
func (s *service) request(kind, path string) {
	select {
	case s.commands <- action{kind, path}:
	case <-s.ctx.Done():
	}
}
func (s *service) markFull() {
	select {
	case s.rescan <- struct{}{}:
	default:
	}
}
func (s *service) notify(path string) {
	if s.excluded(path) || strings.HasPrefix(filepath.Base(path), "~$") {
		return
	}
	select {
	case s.events <- path:
	default:
		s.markFull()
	}
}
func (s *service) listen(roots []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Reconnecting an offline share must not interrupt healthy listeners.
	for root, l := range s.listeners {
		if !l.running() || !slices.Contains(roots, root) {
			l.stop()
			delete(s.listeners, root)
		}
	}
	for _, root := range roots {
		if _, exists := s.listeners[root]; exists {
			continue
		}
		ctx, stop := context.WithCancel(s.ctx)
		done := make(chan struct{})
		s.listeners[root] = listener{stop, done}
		go func() {
			defer close(done)
			watch(ctx, root, s.notify, s.markFull)
		}()
	}
}
func (s *service) loop() {
	defer close(s.stopped)
	defer s.worker.stop()
	periodic := time.NewTicker(30 * time.Minute)
	reconnect := time.NewTicker(time.Minute)
	defer periodic.Stop()
	defer reconnect.Stop()
	debounce := time.NewTimer(time.Hour)
	debounce.Stop()
	defer debounce.Stop()
	files := make(map[string]bool)
	paused, work, dirty := false, false, false
	s.markFull()
	for {
		var next <-chan time.Time
		if work && !paused {
			next = time.After(time.Millisecond)
		}
		var err error
		var task action
		select {
		case <-s.ctx.Done():
			return
		case task = <-s.commands:
			if task.kind == "pause" {
				paused = !paused
				s.mu.Lock()
				s.state.paused = paused
				s.mu.Unlock()
				if paused {
					s.worker.stop()
					s.pid.Store(0)
					continue
				}
				task.kind = "refresh"
			}
		case <-periodic.C:
			task.kind = "refresh"
		case <-reconnect.C:
			st := s.snapshot()
			if st.failed == 0 && st.message == "" {
				continue
			}
			task.kind = "refresh"
		case <-s.rescan:
			task.kind = "refresh"
		case p := <-s.events:
			if dirty {
				continue
			}
			if len(files) == 0 && !paused {
				debounce.Reset(220 * time.Millisecond)
			}
			if len(files) < 2048 {
				files[p] = true
			} else {
				dirty = true
			}
			continue
		case <-debounce.C:
			task.kind = "change"
		case <-next:
			work, err = s.batch()
			if !work || err != nil {
				s.finish()
				s.worker.stop()
				s.pid.Store(0)
			}
		}
		if task.kind != "" {
			switch task.kind {
			case "add":
				err = index.Add(s.db, task.path)
			case "remove":
				err = index.Remove(s.db, task.path)
			}
			if err == nil && task.kind != "change" {
				roots, e := index.Roots(s.db)
				err = e
				if err == nil {
					s.listen(roots)
				}
			}
			if err == nil {
				if paused {
					s.refreshCounts()
					continue
				}
				if dirty && task.kind == "change" {
					task.kind = "refresh"
				}
				debounce.Stop()
				err = s.sync(task.kind, files)
				dirty = false
				clear(files)
				work = err == nil
			}
		}
		if err != nil && s.ctx.Err() == nil {
			s.mu.Lock()
			s.state.message = err.Error()
			var sqliteErr interface{ Code() int }
			if errors.As(err, &sqliteErr) {
				stage := task.kind
				if stage == "" {
					stage = "index_batch"
				}
				s.state.lastDBStage, s.state.lastDBCode = stage, sqliteErr.Code()
				if sqliteErr.Code()&255 == 14 {
					s.state.message = "索引文件无法打开 (14) · F12"
				}
			}
			s.state.scanning = false
			s.mu.Unlock()
		}
	}
}

func (s *service) excluded(path string) bool {
	return within(filepath.Dir(s.path), path) && strings.EqualFold(filepath.Base(filepath.Dir(s.path)), "SuSearchData") || path == s.path || strings.HasPrefix(path, s.path+"-")
}
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
func eligible(path string) bool {
	return !strings.HasPrefix(filepath.Base(path), "~$") && doc.Supported(strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")))
}
func (s *service) directoryChange(paths map[string]bool) bool {
	names := make(map[string]bool)
	for p := range paths {
		if runtime.GOOS == "windows" {
			// Both spellings of a case-only rename still resolve on Windows.
			// A walk gets the current spelling from the parent directory.
			key := strings.ToLower(p)
			if names[key] {
				return true
			}
			names[key] = true
		}
		if info, e := os.Lstat(p); e == nil && info.IsDir() {
			return true
		}
	}
	return false
}
func (s *service) sync(kind string, changed map[string]bool) error {
	roots, err := index.Roots(s.db)
	if err != nil {
		return err
	}
	full := kind != "change" || len(changed) == 0 || s.directoryChange(changed)
	s.mu.Lock()
	s.state.roots = roots
	if full {
		s.state.message = ""
	}
	s.state.scanning = full
	if s.current == nil {
		s.current = &runStats{Action: kind, Full: full, ByType: make(map[string]typeStats), started: time.Now()}
	}
	s.current.Full = s.current.Full || full
	s.current.Changes += len(changed)
	s.mu.Unlock()
	begin := time.Now()
	if full {
		for _, root := range roots {
			if err = s.scan(root, kind, changed); err != nil {
				return err
			}
		}
	} else {
		err = s.changes(roots, changed)
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.current.ScanMS += elapsed(begin)
	s.state.scanning = false
	s.mu.Unlock()
	return s.refreshCounts()
}
func (s *service) changes(roots []string, paths map[string]bool) error {
	tx, err := s.db.BeginTx(s.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	reg, err := index.PrepareRegister(tx)
	if err != nil {
		return err
	}
	for p := range paths {
		for _, root := range roots {
			if !within(root, p) {
				continue
			}
			info, e := os.Lstat(p)
			if os.IsNotExist(e) {
				if dir, check := os.Stat(root); check == nil && dir.IsDir() {
					// The notification does not distinguish a deleted directory
					// from a temporary file. Match just this path and descendants
					// with an indexed range bounded by the path separator.
					_, err = tx.Exec("DELETE FROM files WHERE path=? OR (path>=? AND path<?)", p, p+string(filepath.Separator), p+string(filepath.Separator+1))
				}
			} else if e == nil && info.Mode().IsRegular() && eligible(p) {
				var id int64
				id, err = reg.Register(root, p, info.Size(), info.ModTime().UnixNano(), true)
				if id > 0 && (s.priority == 0 || id < s.priority) {
					s.priority = id
				}
			}
			if err != nil {
				return err
			}
			break
		}
	}
	return tx.Commit()
}

// Only prune after a complete walk. A disconnected drive or unreadable
// subtree must not remove the last searchable copy of its documents.
func (s *service) scan(root, kind string, changed map[string]bool) error {
	conn, err := s.db.Conn(s.ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.ExecContext(s.ctx, "CREATE TEMP TABLE IF NOT EXISTS seen(path TEXT PRIMARY KEY) WITHOUT ROWID; DELETE FROM temp.seen")
	if err != nil {
		return err
	}
	var tx *sql.Tx
	var seen *sql.Stmt
	var reg *index.Registrar
	begin := func() error {
		tx, err = conn.BeginTx(s.ctx, nil)
		if err != nil {
			return err
		}
		seen, err = tx.Prepare("INSERT INTO temp.seen VALUES (?)")
		if err != nil {
			return err
		}
		reg, err = index.PrepareRegister(tx)
		return err
	}
	defer func() {
		if tx != nil {
			tx.Rollback()
		}
	}()
	if err := begin(); err != nil {
		return err
	}
	complete, count := true, 0
	progress := time.Now()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if walkErr != nil || (p == root && !d.IsDir()) {
			complete = false
			return nil
		}
		if s.excluded(p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !eligible(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			complete = false
			return nil
		}
		if _, err = seen.Exec(p); err != nil {
			return err
		}
		// A save/rename event is stronger than unchanged size and mtime,
		// even if another event in the same batch required a full walk.
		if _, err = reg.Register(root, p, info.Size(), info.ModTime().UnixNano(), changed[p]); err != nil {
			return err
		}
		count++
		if count%400 == 0 {
			if err = tx.Commit(); err != nil {
				return err
			}
			if time.Since(progress) > 300*time.Millisecond {
				if err = s.refreshCounts(); err != nil {
					return err
				}
				progress = time.Now()
			}
			return begin()
		}
		return err
	})
	if err != nil {
		return err
	}
	if complete {
		_, err = tx.Exec("DELETE FROM files WHERE root=? AND path NOT IN (SELECT path FROM temp.seen)", root)
		if err != nil {
			return err
		}
		if err = schedulePDFRefresh(tx, root); err != nil {
			return err
		}
		// Never invalidate a previously usable partial result on an
		// unavailable drive just because another root is being retried.
		if kind == "failed" || kind == "all" {
			where := "state='error'"
			if kind == "all" {
				where = "state IN ('partial','error','empty')"
			}
			if _, err = tx.Exec("UPDATE files SET state='pending',message='' WHERE root=? AND "+where, root); err != nil {
				return err
			}
		}
	} else {
		s.mu.Lock()
		s.state.message = "部分目录暂时无法读取，已保留上次索引"
		s.mu.Unlock()
	}
	return tx.Commit()
}

// Previously misdecoded PDFs can be marked ready. Queue them once per
// reachable root, committing the marker together with the durable queue.
func schedulePDFRefresh(tx *sql.Tx, root string) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS pdf_refresh (
		root TEXT PRIMARY KEY REFERENCES roots(path) ON DELETE CASCADE, revision INTEGER NOT NULL)`); err != nil {
		return err
	}
	result, err := tx.Exec(`INSERT INTO pdf_refresh(root,revision) VALUES (?,1)
		ON CONFLICT(root) DO UPDATE SET revision=excluded.revision WHERE revision<excluded.revision`, root)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	_, err = tx.Exec("UPDATE files SET state='pending', message='' WHERE root=? AND ext='pdf' AND state!='pending'", root)
	return err
}

type pending struct {
	id, size  int64
	path, ext string
}

func (s *service) batch() (bool, error) {
	rows, err := s.db.QueryContext(s.ctx, "SELECT id,size,path,ext FROM files WHERE state='pending' AND id>=? ORDER BY id LIMIT 24", s.priority)
	if err != nil {
		return false, err
	}
	var files []pending
	for rows.Next() {
		var f pending
		if err = rows.Scan(&f.id, &f.size, &f.path, &f.ext); err != nil {
			rows.Close()
			return false, err
		}
		files = append(files, f)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return false, err
	}
	if len(files) == 0 {
		if s.priority > 0 {
			s.priority = 0
			return true, nil
		}
		return false, nil
	}
	tx, err := s.db.BeginTx(s.ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	begin := time.Now()
	done := make(map[string]int)
	for _, f := range files {
		if s.ctx.Err() != nil {
			return false, s.ctx.Err()
		}
		if s.worker.count >= 300 {
			s.worker.stop()
		}
		if s.worker.cmd == nil {
			if err = s.worker.start(s.ctx, filepath.Dir(s.path)); err != nil {
				return false, err
			}
			s.pid.Store(int32(s.worker.cmd.Process.Pid))
			s.mu.Lock()
			s.current.WorkerStarts++
			s.mu.Unlock()
		}
		if _, err = tx.Exec("DELETE FROM blocks WHERE file_id=?", f.id); err != nil {
			return false, err
		}
		t := time.Now()
		state, err := index.Store(tx, f.id, func(emit func(string, string) error) (string, error) { return s.worker.extract(f.path, emit) })
		if err != nil {
			return false, err
		}
		done[state]++
		s.mu.Lock()
		s.current.Processed++
		s.current.WorkerWaitMS += float64(s.worker.wait.Microseconds()) / 1000
		s.current.SourceBytes += f.size
		stat := s.current.ByType[f.ext]
		stat.Files++
		stat.MS += elapsed(t)
		if state == "error" {
			stat.Errors++
		}
		s.current.ByType[f.ext] = stat
		s.mu.Unlock()
		if time.Since(begin) > 180*time.Millisecond || len(s.commands) > 0 || len(s.events) > 0 {
			break
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	// The service is the only writer here. Publish a fresh map so existing
	// UI snapshots remain immutable while avoiding two GROUP BY scans for
	// every 24 documents.
	s.mu.Lock()
	counts := maps.Clone(s.state.states)
	for state, n := range done {
		counts[state] += n
		counts["pending"] -= n
	}
	if counts["pending"] == 0 {
		delete(counts, "pending")
	}
	s.state.updateCounts(counts)
	s.mu.Unlock()
	return true, nil
}
func (s *service) refreshCounts() error {
	counts, err := grouped(s.db, "state")
	if err != nil {
		return err
	}
	formats, err := grouped(s.db, "ext")
	if err != nil {
		return err
	}
	roots, err := index.Roots(s.db)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.roots = roots
	s.state.formats = formats
	s.state.updateCounts(counts)
	return nil
}
func (st *status) updateCounts(counts map[string]int) {
	st.total = 0
	for _, n := range counts {
		st.total += n
	}
	st.states = counts
	st.pending = counts["pending"]
	st.issues = counts["error"] + counts["partial"] + counts["empty"]
	st.revision++
}
func grouped(db *sql.DB, field string) (map[string]int, error) {
	rows, err := db.Query("SELECT " + field + ",count(*) FROM files GROUP BY " + field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int)
	for rows.Next() {
		var k string
		var n int
		if err = rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		result[k] = n
	}
	return result, rows.Err()
}

type issue struct{ Path, State, Message string }

func (s *service) issues(offset, limit int) ([]issue, error) {
	rows, err := s.db.Query("SELECT path,state,message FROM files WHERE state IN ('error','partial','empty') ORDER BY CASE state WHEN 'error' THEN 0 WHEN 'partial' THEN 1 ELSE 2 END,id LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []issue
	for rows.Next() {
		var item issue
		if err = rows.Scan(&item.Path, &item.State, &item.Message); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}
