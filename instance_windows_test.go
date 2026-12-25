package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

func TestWakeHiddenDesktopForSameIndex(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	path := filepath.Join(dir, "索引.db")
	release, existing, err := acquireDesktop(path, true)
	if err != nil || existing {
		t.Fatal(existing, err)
	}
	defer release()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	other, existing, err := acquireDesktop(filepath.Join(dir, "other.db"), true)
	if err != nil || existing {
		t.Fatal(existing, err)
	}
	defer other()

	class, _ := windows.UTF16PtrFromString("SuSearch.Main")
	wc := win.WNDCLASSEX{LpfnWndProc: syscall.NewCallback(win.DefWindowProc), HInstance: win.GetModuleHandle(nil), LpszClassName: class}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		t.Fatal("register test class")
	}
	defer win.UnregisterClass(class)
	hwnd := win.CreateWindowEx(0, class, nil, 0, 0, 0, 20, 20, 0, 0, wc.HInstance, nil)
	if hwnd == 0 {
		t.Fatal("create hidden test window")
	}
	defer win.DestroyWindow(hwnd)
	bindDesktop(hwnd, path)
	defer unbindDesktop(hwnd, path)
	duplicate, existing, err := acquireDesktop(strings.ToUpper(path), true)
	if duplicate != nil {
		duplicate()
	}
	if err != nil || !existing {
		t.Fatal(existing, err)
	}
	var msg win.MSG
	if !win.PeekMessage(&msg, hwnd, instanceMessage, instanceMessage, win.PM_REMOVE) {
		t.Fatal("missing wake-up message")
	}
}
