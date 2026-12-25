package desktop

import (
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var monitorFromRect = windows.NewLazySystemDLL("user32.dll").NewProc("MonitorFromRect")
var frameRect = windows.NewLazySystemDLL("user32.dll").NewProc("FrameRect")

func workArea(hwnd win.HWND, proposed *win.RECT) screenRect {
	var monitor win.HMONITOR
	if proposed != nil {
		// During a move the old HWND can still be on the other screen.
		h, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(proposed)), win.MONITOR_DEFAULTTONEAREST)
		monitor = win.HMONITOR(h)
	} else {
		monitor = win.MonitorFromWindow(hwnd, win.MONITOR_DEFAULTTONEAREST)
	}
	var info win.MONITORINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	if win.GetMonitorInfo(monitor, &info) {
		return screenRect(info.RcWork)
	}
	var primary win.RECT
	win.SystemParametersInfo(0x0030, 0, unsafe.Pointer(&primary), 0)
	return screenRect(primary)
}

func (a *window) applyDPI(dpi int) {
	// Only glyphs and icons depend on the display scale. Preserve the user's
	// rendering preference, the selected family and solid brushes.
	a.dpi = max(96, dpi)
	for _, bitmap := range a.icons {
		win.DeleteObject(win.HGDIOBJ(bitmap))
	}
	clear(a.icons)
	a.refreshFonts()
}

func (a *window) setTextMode(mode string) {
	if a.textMode == mode {
		return
	}
	a.textMode = mode
	a.refreshFonts()
	if a.hwnd != 0 {
		a.resize()
	}
}

func (a *window) refreshFonts() {
	// The native EDIT borrows its HFONT until WM_SETFONT replaces it.
	defer releaseFonts(a.fonts)
	a.fonts = make(map[int]win.HFONT)
	if a.edit == 0 {
		return
	}
	font := a.font(16)
	win.SendMessage(a.edit, win.WM_SETFONT, uintptr(font), 1)
	dc := win.GetDC(a.edit)
	previous := win.SelectObject(dc, win.HGDIOBJ(font))
	var tm win.TEXTMETRIC
	win.GetTextMetrics(dc, &tm)
	a.editHeight = max(a.px(16), tm.TmHeight)
	win.SelectObject(dc, previous)
	win.ReleaseDC(a.edit, dc)
}
