// Package crashlog records abnormal exits of the single desktop process.
package crashlog

import (
	"io"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/wlyzqm/SuSearch/internal/release"
)

type Session struct{ path string }

// Start runs after acquiring the desktop instance lock. Leave an old crash
// untouched unless the previous desktop left a running marker behind.
func Start(dbPath string) *Session {
	path := dbPath + ".running"
	if err := os.Rename(path, dbPath+".crash.log"); err != nil && !os.IsNotExist(err) {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil
	}
	if _, err := f.WriteString("SuSearch " + release.Version + "\n"); err != nil {
		f.Close()
		os.Remove(path)
		return nil
	}
	// SetCrashOutput duplicates f. If that fails the marker still records
	// an unclean exit, as it does for native faults and forced termination.
	debug.SetCrashOutput(f, debug.CrashOptions{})
	f.Close()
	return &Session{path: path}
}

// Finish should be deferred directly. The runtime prints an unhandled panic
// after unwinding defers, so keep the file installed on the panic path.
func (s *Session) Finish() {
	if cause := recover(); cause != nil {
		panic(cause)
	}
	if s != nil && s.path != "" {
		debug.SetCrashOutput(nil, debug.CrashOptions{})
		os.Remove(s.path)
		s.path = ""
	}
}

var (
	header     = regexp.MustCompile(`^SuSearch ([0-9]{1,4}(?:\.[0-9]{1,4}){1,3})$`)
	stackStart = regexp.MustCompile(`(?m)^(?:goroutine [0-9]+ [^\n]*\]|runtime stack):\r?$`)
	// Accept Go symbols only. Never pass through panic text, arguments,
	// package paths, source filenames, register values or memory addresses.
	frame = regexp.MustCompile(`(?m)^((?:github\.com/wlyzqm/SuSearch/internal/[A-Za-z_]+|main|runtime|syscall|sync|reflect|testing)\.` +
		`(?:\(\*?[A-Za-z0-9_]+\)\.)?[A-Za-z_][A-Za-z0-9_.]*)\([^\n]*\)\r?\n\t[^\n]*?\.go:([0-9]{1,7})(?: |\r?$)`)
)

// Previous exports only the last interrupted session, never the current one.
func Previous(dbPath string) map[string]any {
	f, err := os.Open(dbPath + ".crash.log")
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return nil
	}
	first, trace, ok := strings.Cut(string(data), "\n")
	version := header.FindStringSubmatch(first)
	if !ok || version == nil {
		return nil
	}
	kind, source := "unclean_exit", "session_start"
	stack := []string{}
	if trace != "" {
		source = "crash_output"
	}
	if start := stackStart.FindStringIndex(trace); start != nil {
		for _, match := range frame.FindAllStringSubmatch(trace[start[1]:], 16) {
			fn := strings.TrimPrefix(match[1], "github.com/wlyzqm/SuSearch/internal/")
			stack = append(stack, fn+":"+match[2])
		}
		if len(stack) > 0 {
			kind = "fatal_error"
			if strings.HasPrefix(trace, "panic: ") {
				kind = "panic"
			}
		}
	}
	return map[string]any{
		"version": version[1], "type": kind, "stack": stack,
		"time": st.ModTime().UTC().Format(time.RFC3339), "time_source": source,
	}
}
