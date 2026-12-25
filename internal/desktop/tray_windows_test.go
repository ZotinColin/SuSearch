package desktop

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/winshell"
)

func TestDesktopTrayAccess(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win.OleInitialize()
	defer win.OleUninitialize()
	h := win.CreateWindowEx(0, str("STATIC"), nil, win.WS_OVERLAPPEDWINDOW, 0, 0, 320, 200, 0, 0, win.GetModuleHandle(nil), nil)
	if h == 0 {
		t.Fatal("create test window")
	}
	defer win.DestroyWindow(h)
	a := &window{hwnd: h}
	defer a.removeTray()
	a.installTray()
	exe, _ := os.Executable()
	access := winshell.AccessReport(exe)
	t.Logf("tray=%v startup_dir=%v system_temp=%v", a.trayReport(), access["startup_dir_add_file"], access["system_temp_add_file"])
	// Simulate Explorer being unavailable independently of the CI desktop.
	a.removeTray()
	win.ShowWindow(h, win.SW_SHOWNOACTIVATE)
	a.closeToTray()
	if win.IsWindowVisible(h) || win.IsIconic(h) || win.GetWindowThreadProcessId(h, nil) == 0 {
		t.Fatal("tray unavailable: expected the window to stay hidden and alive")
	}
}

func TestNotifyIconLayout(t *testing.T) {
	data := (&window{hwnd: 42}).trayData()
	size, version, balloon := uint32(976), uintptr(816), uintptr(968)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		size, version, balloon = 956, 800, 952
	}
	if data.CbSize != size || unsafe.Offsetof(data.UVersion) != version ||
		unsafe.Offsetof(data.HBalloonIcon) != balloon || data.HWnd != 42 || data.UID != trayIconID {
		t.Fatalf("unexpected NOTIFYICONDATAW layout or identity: size %d", data.CbSize)
	}
}
