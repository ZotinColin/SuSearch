package catalog

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wlyzqm/SuSearch/internal/filetype"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func (s *Service) excluded(path string) bool {
	dir := filepath.Dir(s.path)
	if strings.EqualFold(filepath.Base(dir), "SuSearchData") && within(dir, path) {
		return true
	}
	if !strings.EqualFold(filepath.Dir(path), dir) {
		return false
	}
	name := filepath.Base(path)
	return strings.EqualFold(path, s.path) || strings.HasPrefix(path, s.path+"-") ||
		strings.EqualFold(path, s.path+".running") || strings.EqualFold(path, s.path+".crash.log") ||
		strings.EqualFold(name, "settings.json") || strings.EqualFold(name, "mcp.token")
}
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func ignoredTree(name string) bool {
	return strings.EqualFold(name, ".git") || strings.EqualFold(name, "node_modules")
}

// Only check components below the explicitly chosen root. A user can add a
// dependency directory itself, or an individual project nested inside it.
func scansPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if ignoredTree(name) {
			return false
		}
	}
	return true
}

func (s *Service) directoryChanges(paths map[string]bool) (dirs map[string]bool, full bool) {
	dirs = make(map[string]bool)
	names := make(map[string]bool)
	for p := range paths {
		if s.ctx.Err() != nil {
			break
		}
		if runtime.GOOS == "windows" {
			// Both spellings of a case-only rename still resolve on Windows.
			// A walk gets the current spelling from the parent directory.
			key := strings.ToLower(p)
			if names[key] {
				return nil, true
			}
			names[key] = true
		}
		if info, e := os.Lstat(p); e == nil && info.IsDir() {
			dirs[p] = true
		}
	}
	return dirs, false
}

// A directory walk handles its own descendant events, including forced
// reindexing of files saved without changing their size or timestamps.
func underChangedDir(path string, dirs map[string]bool) bool {
	for parent := filepath.Dir(path); parent != path; parent = filepath.Dir(path) {
		if dirs[parent] {
			return true
		}
		path = parent
	}
	return false
}

func (s *Service) sync(kind string, changed map[string]bool) error {
	roots, err := index.Roots(s.db)
	if err != nil {
		return err
	}
	types := filetype.Selection(s.requested.Load())
	switching := !s.configured || types != s.enabled
	full := switching || kind != "change" || len(changed) == 0
	var dirs map[string]bool
	if !full {
		dirs, full = s.directoryChanges(changed)
	}
	s.mu.Lock()
	previous := s.state.Roots
	adding := !switching && kind == "add" && len(previous) != 0
	if adding {
		full = false
	}
	s.state.Roots = roots
	if full {
		s.state.Message = ""
	}
	s.state.Scanning = full || adding || len(dirs) > 0
	if s.current == nil {
		s.current = &RunStats{Action: kind, Full: full, ByType: make(map[string]typeStats), started: time.Now()}
	}
	s.current.Full = s.current.Full || full
	s.current.Changes += len(changed)
	s.mu.Unlock()
	begin := time.Now()
	if switching {
		if err := s.applyTypes(types); err != nil {
			return err
		}
	}
	if full || adding {
		for _, root := range roots {
			// Roots are canonical paths sorted by index.Roots. A second add
			// must not walk directories already covered by their listeners.
			if _, known := slices.BinarySearch(previous, root); adding && known {
				continue
			}
			if err = s.scan(root, root, kind, changed); err != nil {
				return err
			}
		}
	} else {
		err = s.changes(roots, changed, dirs)
		if err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.current.ScanMS += elapsed(begin)
	s.state.Scanning = false
	s.mu.Unlock()
	return s.refreshCounts()
}

// Remove disabled file names and their cascading body blocks independently
// of directory availability. A failed walk must only preserve enabled types.
func (s *Service) applyTypes(types filetype.Selection) error {
	if s.configured && types == s.enabled {
		return nil
	}
	exts, err := grouped(s.db, "ext")
	if err != nil {
		return err
	}
	s.configured = false
	for ext := range exts {
		if types.Enabled(ext) {
			continue
		}
		// Commit in bounded batches so a large opt-out can release WAL
		// space and resume on the next startup if interrupted.
		const batch = 128
		for {
			result, err := s.db.ExecContext(s.ctx, "DELETE FROM files WHERE id IN (SELECT id FROM files WHERE ext=? LIMIT ?)", ext, batch)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n < batch {
				break
			}
		}
	}
	s.enabled, s.configured = types, true
	return nil
}

func (s *Service) changes(roots []string, paths, dirs map[string]bool) error {
	for dir := range dirs {
		if underChangedDir(dir, dirs) {
			continue
		}
		for _, root := range roots {
			if scansPath(root, dir) {
				if err := s.scan(root, dir, "change", paths); err != nil {
					return err
				}
				break
			}
		}
	}
	if len(dirs) == len(paths) {
		return nil
	}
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
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if s.excluded(p) || strings.HasPrefix(filepath.Base(p), "~$") || len(dirs) > 0 && (dirs[p] || underChangedDir(p, dirs)) {
			continue
		}
		for _, root := range roots {
			if !scansPath(root, p) {
				continue
			}
			info, e := os.Lstat(p)
			if os.IsNotExist(e) {
				if dir, check := os.Stat(root); check == nil && dir.IsDir() {
					err = pruneSubtree(tx, p, false)
				}
			} else if e == nil && info.Mode().IsRegular() && s.enabled.Enabled(filetype.Ext(p)) {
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

// Match just this path and its descendants using an indexed range bounded
// by the separator. A deleted item may have been a file or a directory.
func pruneSubtree(tx *sql.Tx, path string, keepSeen bool) error {
	query := "DELETE FROM files WHERE (path=? OR (path>=? AND path<?))"
	if keepSeen {
		query += " AND path NOT IN (SELECT path FROM temp.seen)"
	}
	_, err := tx.Exec(query, path, path+string(filepath.Separator), path+string(filepath.Separator+1))
	return err
}

// Only prune after a complete walk. A disconnected drive or unreadable
// subtree must not remove the last searchable copy of its documents.
func (s *Service) scan(root, start, kind string, changed map[string]bool) error {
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
	skipped := rootStats{types: s.enabled}
	progress := time.Now()
	err = filepath.WalkDir(start, func(p string, d fs.DirEntry, walkErr error) error {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if walkErr != nil || (p == start && !d.IsDir()) {
			complete = false
			return nil
		}
		if s.excluded(p) || p != root && ignoredTree(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), "~$") {
			return nil
		}
		ext := filetype.Ext(d.Name())
		if !s.enabled.Enabled(ext) {
			// Incremental walks cannot subtract previous files without
			// retaining their paths. Keep only whole-root snapshots.
			if start == root {
				if info, e := d.Info(); e == nil {
					skipped.add(skipExtension(d.Name(), ext), 1, info.Size())
				} else {
					skipped.partial = true
				}
			}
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
		if start != root {
			if err = pruneSubtree(tx, start, true); err != nil {
				return err
			}
			return tx.Commit()
		}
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
		s.state.Message = "部分目录暂时无法读取，已保留上次索引"
		s.mu.Unlock()
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if start == root {
		skipped.partial = skipped.partial || !complete
		s.mu.Lock()
		s.skipped[root] = skipped
		s.mu.Unlock()
	}
	return nil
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
