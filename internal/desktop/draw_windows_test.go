package desktop

import (
	"runtime"
	"syscall"
	"testing"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

func TestEditAndDrawDuringResize(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	c := canvas{dpi: 96, fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}
	defer c.release()
	edit := win.CreateWindowEx(0, str("EDIT"), nil, win.WS_POPUP, 0, 0, 820, 36, 0, 0, win.GetModuleHandle(nil), nil)
	if edit == 0 {
		t.Fatal("create hidden EDIT")
	}
	defer win.DestroyWindow(edit)
	// Re-enter Go while Windows holds a pointer to the text, before EDIT
	// reads or writes the buffer.
	var old uintptr
	proc := syscall.NewCallback(func(hwnd win.HWND, msg uint32, wp, lp uintptr) uintptr {
		if msg == win.WM_SETTEXT || msg == win.WM_GETTEXT {
			runtime.GC()
		}
		return win.CallWindowProc(old, hwnd, msg, wp, lp)
	})
	old = win.SetWindowLongPtr(edit, win.GWLP_WNDPROC, proc)
	if old == 0 {
		t.Fatal("subclass EDIT")
	}
	defer win.SetWindowLongPtr(edit, win.GWLP_WNDPROC, old)

	resources := windows.NewLazySystemDLL("user32.dll").NewProc("GetGuiResources")
	var warm uintptr
	for i := range 20 {
		width, icon := 820, "maximize"
		if i%2 != 0 {
			width, icon = 1920, "restore"
		}
		if !win.SetWindowPos(edit, 0, 0, 0, int32(width), 36, win.SWP_NOZORDER|win.SWP_NOACTIVATE) {
			t.Fatal("resize EDIT")
		}
		value := "合同📄 " + icon
		sendText(edit, win.WM_SETTEXT, 0, str(value))
		var buf [4097]uint16
		sendText(edit, win.WM_GETTEXT, uintptr(len(buf)), &buf[0])
		if got := windows.UTF16ToString(buf[:]); got != value {
			t.Fatalf("edit text %q, want %q", got, value)
		}
		c.dc = win.GetDC(edit)
		if c.dc == 0 {
			t.Fatal("get edit DC")
		}
		c.icon(icon, width-24, 8, 18, blue)
		c.mark(rect{8, 0, width - 48, 36}, value, 16, ink, []string{icon})
		win.ReleaseDC(edit, c.dc)
		count, _, _ := resources.Call(uintptr(windows.CurrentProcess()), 0)
		if i == 3 {
			warm = count
		}
		if i == 19 && (warm == 0 || count > warm+2 || len(c.icons) != 2 || c.iconDC == 0) {
			t.Fatalf("GDI handles %d -> %d, cached icons %d", warm, count, len(c.icons))
		}
	}
	c.releaseIcons()
	if c.iconDC != 0 || len(c.icons) != 0 {
		t.Fatal("icon DC or bitmaps retained after reset")
	}
}
