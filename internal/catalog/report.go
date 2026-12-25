package catalog

import (
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wlyzqm/SuSearch/internal/index"
	"github.com/wlyzqm/SuSearch/internal/release"
)

type typeStats struct {
	Files  int     `json:"files"`
	MS     float64 `json:"ms"`
	Errors int     `json:"errors"`
}
type RunStats struct {
	Action       string               `json:"action"`
	Full         bool                 `json:"full"`
	Changes      int                  `json:"changes"`
	Processed    int                  `json:"processed"`
	SourceBytes  int64                `json:"source_bytes"`
	MS           float64              `json:"ms"`
	ScanMS       float64              `json:"scan_ms"`
	WorkerStarts int                  `json:"worker_starts"`
	WorkerWaitMS float64              `json:"worker_wait_ms"`
	ByType       map[string]typeStats `json:"by_type"`
	started      time.Time
}
type queryStats struct {
	Scope   string  `json:"scope"`
	MS      float64 `json:"ms"`
	Results int     `json:"results"`
	More    bool    `json:"more"`
}

func elapsed(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }
func (s *Service) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return
	}
	s.current.MS = elapsed(s.current.started)
	s.runs = append([]RunStats{*s.current}, s.runs...)
	if len(s.runs) > 10 {
		s.runs = s.runs[:10]
	}
	s.current = nil
}
func (s *Service) logQuery(q queryStats) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append([]queryStats{q}, s.queries...)
	if len(s.queries) > 30 {
		s.queries = s.queries[:30]
	}
}
func FileSize(p string) float64 {
	info, e := os.Stat(p)
	if e != nil {
		return 0
	}
	return float64(info.Size()*100/(1<<20)) / 100
}
func (s *Service) Report() map[string]any {
	var sqlite string
	s.db.QueryRow("SELECT sqlite_version()").Scan(&sqlite)
	env := map[string]any{"system": runtime.GOOS, "build": release.Version, "go": runtime.Version(), "sqlite": sqlite, "uptime_s": elapsed(s.start) / 1000, "logical_cpus": runtime.NumCPU(), "worker_limit_mib": workerLimit}
	platformStats(env, filepath.Dir(s.path), int(s.pid.Load()))
	counts, _ := grouped(s.db, "state")
	formats, _ := grouped(s.db, "ext")
	roots, _ := index.Roots(s.db)
	total := 0
	for _, v := range counts {
		total += v
	}
	categories := map[string]int{}
	failedTypes := map[string]int{}
	if rows, err := s.db.Query("SELECT ext,message FROM files WHERE state='error' ORDER BY id DESC LIMIT 500"); err == nil {
		defer rows.Close()
		for rows.Next() {
			var ext, msg string
			if rows.Scan(&ext, &msg) != nil {
				continue
			}
			cat := "format"
			switch {
			case strings.Contains(msg, "密码") || strings.Contains(msg, "加密"):
				cat = "encrypted"
			case strings.Contains(msg, "编码") || strings.Contains(msg, "UTF"):
				cat = "encoding"
			case strings.Contains(msg, "中断"):
				cat = "worker"
			case strings.Contains(msg, "超过"):
				cat = "limit"
			case strings.Contains(msg, "denied"):
				cat = "access"
			}
			categories[cat]++
			failedTypes[ext]++
		}
	}
	info := map[string]any{"schema": index.SchemaVersion, "files": total, "states": counts, "formats": formats, "roots": len(roots), "db_mib": FileSize(s.path), "wal_mib": FileSize(s.path + "-wal"), "recent_errors": categories, "failed_types": failedTypes, "disk_free_mib": env["disk_free_mib"]}
	// Header counters include committed WAL changes without walking the
	// index. A dbstat scan here would stall F12 on multi-gigabyte libraries.
	var pages, pageSize, free int64
	info["avg_kib_per_file"], info["reusable_mib"] = nil, nil
	if err := s.db.QueryRow("SELECT page_count,page_size,freelist_count FROM pragma_page_count,pragma_page_size,pragma_freelist_count").Scan(&pages, &pageSize, &free); err == nil {
		info["reusable_mib"] = math.Round(float64(free*pageSize)*100/(1<<20)) / 100
		if total > 0 {
			info["avg_kib_per_file"] = math.Round(float64((pages-free)*pageSize)*100/1024/float64(total)) / 100
		}
	}
	delete(env, "disk_free_mib")
	st := s.Snapshot()
	info["last_sqlite_code"], info["last_sqlite_stage"] = st.LastDBCode, st.LastDBStage
	unindexed := s.unindexedStats(roots)
	s.mu.Lock()
	defer s.mu.Unlock()
	var current *RunStats
	if s.current != nil {
		c := *s.current
		c.ByType = maps.Clone(c.ByType)
		c.MS = elapsed(c.started)
		current = &c
	}
	watcher := map[string]any{"paused": st.Paused, "removing": st.Removing, "watching": st.Watching, "failed": st.Failed, "scan_error": st.Message != "", "current_run": current, "recent_runs": s.runs, "queued_paths": len(s.events), "rescan_queued": len(s.rescan) > 0}
	return map[string]any{"format_version": 3, "runtime": env, "index": info, "unindexed": unindexed, "watcher": watcher, "queries": s.queries}
}
