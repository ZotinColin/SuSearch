package desktop

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/lxn/win"
)

// Exercise a real hidden EDIT; the search box must not retain a deleted font
// after switching rendering mode or moving to another display.
func TestTextModeAndDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := &window{}
	defer a.release()
	a.edit = win.CreateWindowEx(0, str("EDIT"), nil, win.WS_POPUP, 0, 0, 300, 50, 0, 0, win.GetModuleHandle(nil), nil)
	if a.edit == 0 {
		t.Fatal("create hidden EDIT")
	}
	defer win.DestroyWindow(a.edit)
	a.applyDPI(96)
	for _, tc := range []struct {
		mode    string
		quality byte
	}{
		{"", win.DEFAULT_QUALITY},
		{"cleartype", win.CLEARTYPE_QUALITY},
		{"sharp", win.NONANTIALIASED_QUALITY},
		{"", win.DEFAULT_QUALITY},
	} {
		a.setTextMode(tc.mode)
		for _, dpi := range []int{a.dpi, 96, 120, 144, 192} {
			if dpi != a.dpi {
				a.applyDPI(dpi)
			}
			if got := win.HFONT(win.SendMessage(a.edit, win.WM_GETFONT, 0, 0)); got == 0 || got != a.font(16) || a.editHeight < a.px(16) {
				t.Fatalf("stale edit font at %d DPI (%q)", dpi, tc.mode)
			}
			for _, size := range []int{11, 12, 13, 14, -15, 16} {
				var f win.LOGFONT
				if win.GetObject(win.HGDIOBJ(a.font(size)), unsafe.Sizeof(f), unsafe.Pointer(&f)) == 0 {
					t.Fatal("read LOGFONT")
				}
				height, weight := max(size, -size), int32(win.FW_NORMAL)
				if size < 0 {
					weight = win.FW_BOLD
				}
				if dpi == 96 && height < 14 {
					height++
				}
				if f.LfHeight != -a.px(height) || f.LfWeight != weight || f.LfQuality != tc.quality || f.LfFaceName[0] == 0 {
					t.Fatalf("mode %q, %d DPI, size %d: height %d weight %d quality %d", tc.mode, dpi, size, f.LfHeight, f.LfWeight, f.LfQuality)
				}
			}
		}
	}
}
