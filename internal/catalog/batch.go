package catalog

import (
	"database/sql"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/wlyzqm/SuSearch/internal/index"
)

type pending struct {
	id, size  int64
	path, ext string
}

func (s *Service) batch() (bool, error) {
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
		if time.Since(begin) > 180*time.Millisecond || len(s.commands) > 0 || len(s.events) > 0 || s.requested.Load() != uint64(s.enabled) {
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
	counts := maps.Clone(s.state.States)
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
func (s *Service) refreshCounts() error {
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
	for root := range s.skipped {
		if _, ok := slices.BinarySearch(roots, root); !ok {
			delete(s.skipped, root)
		}
	}
	s.state.Roots = roots
	s.state.Formats = formats
	s.state.updateCounts(counts)
	return nil
}
func (st *Status) updateCounts(counts map[string]int) {
	st.Total = 0
	for _, n := range counts {
		st.Total += n
	}
	st.States = counts
	st.Pending = counts["pending"]
	st.Issues = counts["error"] + counts["partial"] + counts["empty"]
	st.Revision++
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

type Issue struct{ Path, State, Message string }

func (s *Service) Issues(offset, limit int) ([]Issue, error) {
	rows, err := s.db.Query("SELECT path,state,message FROM files WHERE state IN ('error','partial','empty') ORDER BY CASE state WHEN 'error' THEN 0 WHEN 'partial' THEN 1 ELSE 2 END,id LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Issue
	for rows.Next() {
		var item Issue
		if err = rows.Scan(&item.Path, &item.State, &item.Message); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}
