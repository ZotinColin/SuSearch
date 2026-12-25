package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/index"
)

// The service and the launcher both spawn os.Executable. Use the real parser,
// but simulate the receiving application instead of starting a user's editor.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--worker" {
		catalog.RunWorker()
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "--shell" {
		time.Sleep(35 * time.Millisecond)
		if _, err := os.Stat(os.Args[3]); err != nil {
			os.Exit(2)
		}
		return
	}
	os.Exit(m.Run())
}

func TestWindowUnderIndexLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a Windows desktop")
	}
	path := filepath.Join(t.TempDir(), "search.db")
	db, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var roots []string
	for i := 0; i < 4; i++ {
		dir := t.TempDir()
		roots = append(roots, dir)
		for j := 0; j < 180; j++ {
			body := strings.Repeat(fmt.Sprintf("合同编号 %d-%d • 交付验收记录 example 😀\n", i, j), 35)
			name := filepath.Join(dir, fmt.Sprintf("合同-%03d.txt", j))
			if err := os.WriteFile(name, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer debug.SetGCPercent(debug.SetGCPercent(25))
	ctx, cancel := context.WithCancel(context.Background())
	s := catalog.New(ctx, db, path)
	go s.Run()
	defer func() { cancel(); s.Wait() }()
	done := make(chan error, 1)
	go func() {
		var hwnd win.HWND
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			hwnd = win.FindWindow(str("SuSearch.Main"), nil)
			var pid uint32
			if hwnd != 0 && win.GetWindowThreadProcessId(hwnd, &pid) != 0 && pid == uint32(os.Getpid()) && win.IsWindowVisible(hwnd) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		var pid uint32
		if hwnd == 0 || win.GetWindowThreadProcessId(hwnd, &pid) == 0 || pid != uint32(os.Getpid()) {
			done <- fmt.Errorf("test window not found")
			return
		}
		done <- driveWindow(t, hwnd, s, roots)
		win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
	}()
	if err := Run(s, false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("window exited before test driver closed it")
	}
	if app.lastOpenMS <= 0 || app.lastOpenError != 0 {
		t.Fatalf("launch did not complete: %.2f ms, error %d", app.lastOpenMS, app.lastOpenError)
	}
	if !json.Valid([]byte(app.diagnostic)) {
		t.Fatal("F12 report did not complete while removing a folder")
	}
}

func driveWindow(t *testing.T, hwnd win.HWND, s *catalog.Service, roots []string) error {
	edit := win.GetDlgItem(hwnd, 1)
	if edit == 0 {
		return fmt.Errorf("missing EDIT")
	}
	toggle := func() error {
		for _, command := range []uintptr{win.SC_MAXIMIZE, win.SC_RESTORE} {
			win.SendMessage(hwnd, win.WM_SYSCOMMAND, command, 0)
			if win.IsZoomed(hwnd) != (command == win.SC_MAXIMIZE) {
				return fmt.Errorf("size command %#x failed", command)
			}
			win.InvalidateRect(hwnd, nil, false)
			win.UpdateWindow(hwnd)
			time.Sleep(8 * time.Millisecond)
		}
		return nil
	}
	t.Log("empty index")
	for range 3 {
		if err := toggle(); err != nil {
			return err
		}
	}
	t.Log("add folders, maximize/restore, open files")
	for _, dir := range roots {
		if !s.Request("add", dir) {
			return fmt.Errorf("add request rejected")
		}
	}
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; ; i++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("indexing timed out: %+v", s.Snapshot())
		}
		if err := toggle(); err != nil {
			return err
		}
		if i%5 == 0 {
			runtime.GC()
		}
		if i == 8 || i == 18 {
			sendText(edit, win.WM_SETTEXT, 0, str("合同"))
			sendText(edit, win.WM_SETTEXT, 0, str("验收记录"))
		}
		if i%2 == 0 {
			win.PostMessage(edit, win.WM_KEYDOWN, win.VK_DOWN, 0)
			win.PostMessage(edit, win.WM_KEYDOWN, win.VK_RETURN, 0)
		}
		st := s.Snapshot()
		if i%20 == 0 {
			t.Logf("cycles=%d total=%d pending=%d ready=%d", i+1, st.Total, st.Pending, st.States["ready"])
		}
		if i >= 59 && len(st.Roots) == len(roots) && st.Pending == 0 && st.States["ready"] == 720 {
			t.Logf("completed %d cycles with all documents indexed", i+1)
			break
		}
	}
	if !s.Request("remove", s.Snapshot().Roots[0]) {
		return fmt.Errorf("remove request rejected")
	}
	win.PostMessage(edit, win.WM_KEYDOWN, win.VK_F12, 0)
	deadline = time.Now().Add(20 * time.Second)
	for i := 0; i < 15 || s.Snapshot().Total != 540; i++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("removing directory timed out")
		}
		if err := toggle(); err != nil {
			return err
		}
	}
	return nil
}
