// Package catalog coordinates indexing, file notifications, queries and parser workers.
package catalog

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wlyzqm/SuSearch/internal/filetype"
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

// Status is a point-in-time view. Treat Roots, Formats and States as read-only.
type Status struct {
	Roots                                    []string
	Formats, States                          map[string]int
	Total, Pending, Issues, Watching, Failed int
	Scanning, Paused, Removing               bool
	Revision                                 int64
	Message                                  string
	LastDBStage                              string
	LastDBCode                               int
}

// Service owns the indexing worker. Its caller owns the database and context.
type Service struct {
	ctx        context.Context
	db         *sql.DB
	path       string
	commands   chan action
	events     chan string
	rescan     chan struct{}
	stopped    chan struct{}
	pid        atomic.Int32
	requested  atomic.Uint64
	enabled    filetype.Selection // owned by the scan loop
	configured bool
	mu         sync.Mutex
	state      Status
	worker     worker
	start      time.Time
	current    *RunStats
	runs       []RunStats
	queries    []queryStats
	listeners  map[string]listener
	skipped    map[string]rootStats
	watchers   sync.WaitGroup
	priority   int64
}

func New(ctx context.Context, db *sql.DB, path string) *Service {
	s := &Service{
		ctx: ctx, db: db, path: path, start: time.Now(),
		enabled: filetype.Default(), skipped: make(map[string]rootStats),
		commands: make(chan action, 12), events: make(chan string, 2048),
		rescan: make(chan struct{}, 1), stopped: make(chan struct{}),
		listeners: make(map[string]listener),
	}
	s.requested.Store(uint64(s.enabled))
	return s
}

func (s *Service) Path() string             { return s.path }
func (s *Service) Context() context.Context { return s.ctx }
func (s *Service) Queued() int              { return len(s.events) }
func (s *Service) Wait()                    { <-s.stopped }

// SetTypes coalesces changes, including changes requested before Run starts.
// The writer applies the latest choice; the UI never waits for a scan.
func (s *Service) SetTypes(types filetype.Selection) {
	if s.requested.Swap(uint64(types)) != uint64(types) {
		s.markFull()
	}
}

// Close releases the parser after synchronous use. Run does this on exit.
func (s *Service) Close() {
	s.worker.stop()
	s.pid.Store(0)
}

// SyncOnce runs an indexing command synchronously without starting listeners.
// Use it only when Run is not active.
func (s *Service) SyncOnce(kind string) error {
	return s.syncOnce(kind, nil)
}

func (s *Service) syncOnce(kind string, changed map[string]bool) error {
	if err := s.sync(kind, changed); err != nil {
		return err
	}
	for {
		more, err := s.batch()
		if err != nil {
			return err
		}
		if !more {
			s.finish()
			return nil
		}
	}
}

// Search records aggregate timings only for queries that were not canceled.
func (s *Service) Search(ctx context.Context, q index.Query) ([]index.Hit, bool, error) {
	start := time.Now()
	hits, more, err := index.Search(ctx, s.db, q)
	if ctx.Err() == nil {
		s.logQuery(queryStats{Scope: q.Scope, MS: elapsed(start), Results: len(hits), More: more})
	}
	return hits, more, err
}

func (s *Service) Snapshot() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	for _, l := range s.listeners {
		if l.running() {
			st.Watching++
		} else {
			st.Failed++
		}
	}
	return st
}

// Request never blocks the desktop message loop behind a long directory scan.
// A false return means the command was not queued.
func (s *Service) Request(kind, path string) bool {
	if s.ctx.Err() != nil {
		return false
	}
	select {
	case s.commands <- action{kind, path}:
		return true
	default:
		return false
	}
}
func (s *Service) markFull() {
	select {
	case s.rescan <- struct{}{}:
	default:
	}
}
func (s *Service) notify(path string) {
	if s.excluded(path) || strings.HasPrefix(filepath.Base(path), "~$") {
		return
	}
	select {
	case s.events <- path:
	default:
		s.markFull()
	}
}
func (s *Service) listen(roots []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// index.Roots returns sorted paths. Reconnecting an offline share must
	// not interrupt healthy listeners or require a linear search per root.
	for root, l := range s.listeners {
		if _, keep := slices.BinarySearch(roots, root); !keep || !l.running() {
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
		s.watchers.Go(func() {
			defer close(done)
			watch(ctx, root, func(path string) {
				// Keep dependency churn out of the bounded notification queue.
				if scansPath(root, path) {
					s.notify(path)
				}
			}, s.markFull)
		})
	}
}

// Run handles requests and file notifications until the context is canceled.
func (s *Service) Run() {
	defer close(s.stopped)
	defer s.watchers.Wait()
	defer s.listen(nil)
	defer s.Close()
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
	// Keep the same batch deadline while consuming a burst of file events.
	// Resetting it per event can starve the parser indefinitely.
	var next <-chan time.Time
	for s.ctx.Err() == nil {
		if !work || paused {
			next = nil
		} else if next == nil {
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
				s.state.Paused = paused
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
			st := s.Snapshot()
			if st.Failed == 0 && st.Message == "" {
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
			next = nil
			work, err = s.batch()
			if !work || err != nil {
				s.finish()
				s.worker.stop()
				s.pid.Store(0)
			}
		}
		if task.kind != "" {
			if s.ctx.Err() != nil {
				return
			}
			switch task.kind {
			case "add":
				err = index.Add(s.db, task.path)
			case "remove":
				s.mu.Lock()
				s.state.Removing = true
				s.mu.Unlock()
				err = index.RemoveRoot(s.ctx, s.db, task.path)
			}
			if err == nil && task.kind != "change" {
				roots, e := index.Roots(s.db)
				err = e
				if err == nil {
					s.listen(roots)
				}
			}
			if err == nil {
				switch {
				case paused || task.kind == "remove":
					if paused && task.kind == "refresh" {
						// Disabling types still removes stale hits while paused.
						// Newly enabled types wait for the resume scan.
						err = s.applyTypes(filetype.Selection(s.requested.Load()))
					}
					if err == nil {
						err = s.refreshCounts()
					}
				case task.kind == "add":
					// Leave the debounce timer and events for existing roots
					// intact while scanning newly added roots.
					err = s.sync("add", nil)
					work = work || err == nil
				default:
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
			if task.kind == "remove" {
				s.mu.Lock()
				s.state.Removing = false
				s.mu.Unlock()
			}
		}
		if err != nil && s.ctx.Err() == nil {
			s.mu.Lock()
			s.state.Message = err.Error()
			var sqliteErr interface{ Code() int }
			if errors.As(err, &sqliteErr) {
				stage := task.kind
				if stage == "" {
					stage = "index_batch"
				}
				s.state.LastDBStage, s.state.LastDBCode = stage, sqliteErr.Code()
				if sqliteErr.Code()&255 == 14 {
					s.state.Message = "索引文件无法打开 (14) · F12"
				}
			}
			s.state.Scanning = false
			s.mu.Unlock()
		}
	}
}
