package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/index"
	"golang.org/x/sys/windows"
)

const (
	appName      = "SuSearch"
	timerQuery   = 1
	timerState   = 2
	resultsReady = win.WM_APP + 8
	shellReady   = win.WM_APP + 9
)

type results struct {
	id       int
	hits     []index.Hit
	more     bool
	duration float64
	err      error
}
type window struct {
	canvas
	hwnd, edit     win.HWND
	service        *service
	state          status
	width, height  int
	editHeight     int32
	answer         chan results
	cancel         context.CancelFunc
	sequence       int
	newQuery       bool
	searchRevision int64
	query          index.Query
	results
	words                               []string
	preview                             bool
	selected, top, detailTop, detailMax int
	page, menu                          string
	pageOffset                          int
	issues                              []issue
	diagnostic                          string
	lastOpenError                       uint32
	launchState
	prefs preferences
	trayState
	autoStart        bool
	hotkeyCapture    string
	loginStart       bool
	settingsWarning  string
	prefFocus        int
	diagnosticParent string
	summary          []string
	toast            string
	until            time.Time
	lastSearch       time.Time
	pressed          string
}

var app *window

func alert(msg string) { win.MessageBox(0, str(msg), str(appName), win.MB_ICONERROR) }
func chooseFolder(owner win.HWND, title string) string {
	var name [260]uint16
	cfg := win.BROWSEINFO{HwndOwner: owner, PszDisplayName: &name[0], LpszTitle: str(title), UlFlags: 0x51}
	id := win.SHBrowseForFolder(&cfg)
	if id == 0 {
		return ""
	}
	defer win.CoTaskMemFree(id)
	var path [260]uint16
	if !win.SHGetPathFromIDList(id, &path[0]) {
		return ""
	}
	return windows.UTF16ToString(path[:])
}
func alternateFolder() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win.OleInitialize()
	defer win.OleUninitialize()
	return chooseFolder(0, "程序目录无法写入，请选择本次存放索引的文件夹")
}
func desktop(s *service, startHidden bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win.OleInitialize()
	defer win.OleUninitialize()
	class := str("SuSearch.Main")
	instance := win.GetModuleHandle(nil)
	icon := win.LoadIcon(instance, win.MAKEINTRESOURCE(1))
	wc := win.WNDCLASSEX{Style: win.CS_DBLCLKS, LpfnWndProc: syscall.NewCallback(windowProc), HInstance: instance, HIcon: icon, HIconSm: icon, HCursor: win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)), LpszClassName: class}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return errors.New("无法注册窗口")
	}
	dc := win.GetDC(0)
	dpi := int(win.GetDeviceCaps(dc, win.LOGPIXELSX))
	win.ReleaseDC(0, dc)
	a := &window{canvas: canvas{dpi: max(96, dpi), fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}, service: s, answer: make(chan results, 2), preview: true, query: index.Query{Scope: "all", Limit: 100}}
	app = a
	defer a.release()
	work := workArea(0, nil)
	minW, minH := work.minimum(a.dpi)
	w := max(minW, min(a.px(1184), work.width()-a.px(26)))
	h := max(minH, min(a.px(744), work.height()-a.px(26)))
	a.hwnd = win.CreateWindowEx(0, class, str(appName), win.WS_OVERLAPPEDWINDOW|win.WS_CLIPCHILDREN, work.Left+(work.width()-w)/2, work.Top+(work.height()-h)/2, w, h, 0, 0, instance, nil)
	if a.hwnd == 0 {
		return errors.New("无法创建主窗口")
	}
	a.edit = win.CreateWindowEx(0, str("EDIT"), nil, win.WS_CHILD|win.WS_VISIBLE|win.ES_AUTOHSCROLL, 0, 0, 0, 0, a.hwnd, 1, instance, nil)
	if a.edit == 0 {
		return errors.New("无法创建搜索框")
	}
	a.applyDPI(int(win.GetDpiForWindow(a.hwnd)))
	win.SendMessage(a.edit, win.EM_SETLIMITTEXT, 4096, 0)
	win.SendMessage(a.edit, win.EM_SETCUEBANNER, 1, ptr(str("搜索文件名或正文")))
	a.resize()
	bindDesktop(a.hwnd, s.path)
	a.loginStart = startHidden
	a.installTray()
	err := a.loadSettings()
	if err != nil {
		a.settingsWarning = err.Error()
	}
	if !startHidden {
		win.ShowWindow(a.hwnd, win.SW_SHOW)
		win.SetFocus(a.edit)
		a.showSettingsWarning()
	}
	win.SetTimer(a.hwnd, timerState, 150, 0)
	a.state = s.snapshot()
	a.search()
	var msg win.MSG
	for win.GetMessage(&msg, 0, 0, 0) > 0 {
		if a.hotkeyCapture != "" && (msg.HWnd == a.edit || msg.HWnd == a.hwnd) {
			switch msg.Message {
			case win.WM_KEYDOWN, win.WM_SYSKEYDOWN:
				if a.captureHotkey(int(msg.WParam)) {
					continue
				}
			case win.WM_KEYUP, win.WM_SYSKEYUP:
				a.updateHotkeyCapture()
				continue
			}
		}
		if msg.Message == win.WM_KEYDOWN && (msg.HWnd == a.edit || msg.HWnd == a.hwnd) {
			if a.key(int(msg.WParam)) {
				continue
			}
			if win.GetFocus() == a.edit {
				msg.HWnd = a.edit
			}
		}
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
	if a.cancel != nil {
		a.cancel()
	}
	return nil
}
func (a *window) showSettingsWarning() {
	if msg := a.settingsWarning; msg != "" {
		a.settingsWarning = ""
		a.settingsError(errors.New(msg))
	}
}
func (a *window) inputBox() rect {
	left, right := 148, 328
	if a.width < 720 {
		right = 220
	}
	if a.width < 500 {
		left = 58
	}
	return rect{left, 10, max(70, a.width-left-right), 36}
}
func (a *window) resize() {
	var r win.RECT
	if !win.GetClientRect(a.hwnd, &r) || r.Right <= 0 || r.Bottom <= 0 {
		return
	}
	oldRows := a.pageRows()
	a.width = a.dp(r.Right)
	a.height = a.dp(r.Bottom)
	if a.edit == 0 {
		return
	}
	a.top = clamp(a.top, 0, len(a.hits)-a.visible())
	if a.page != "" && a.pageRows() != oldRows {
		a.scrollPage(0)
	}
	box := a.inputBox()
	win.SetWindowPos(a.edit, 0, a.px(box.x+36), a.px(box.y+box.h/2)-a.editHeight/2, a.px(box.w-69), a.editHeight, win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	a.redraw()
}
func (a *window) redraw() { win.InvalidateRect(a.hwnd, nil, false) }
func (a *window) paint() {
	var ps win.PAINTSTRUCT
	dc := win.BeginPaint(a.hwnd, &ps)
	defer win.EndPaint(a.hwnd, &ps)
	if a.width < 100 || a.height < 100 {
		return
	}
	var client win.RECT
	if !win.GetClientRect(a.hwnd, &client) || client.Right <= 0 || client.Bottom <= 0 {
		return
	}
	w, h := client.Right, client.Bottom
	off := win.CreateCompatibleDC(dc)
	defer win.DeleteDC(off)
	bmp := win.CreateCompatibleBitmap(dc, w, h)
	old := win.SelectObject(off, win.HGDIOBJ(bmp))
	a.dc = off
	win.SetBkMode(off, win.TRANSPARENT)
	win.SelectObject(off, win.GetStockObject(win.NULL_PEN))
	a.targets = a.targets[:0]
	a.layout()
	// Rounding a physical extent to logical units and back can move the
	// last border by one pixel on displays with fractional scaling.
	if a.px(a.width) != w || a.px(a.height) != h {
		frameRect.Call(uintptr(off), uintptr(unsafe.Pointer(&client)), uintptr(a.brushes[border]))
	}
	win.BitBlt(dc, 0, 0, w, h, off, 0, 0, win.SRCCOPY)
	win.SelectObject(off, old)
	win.DeleteObject(win.HGDIOBJ(bmp))
}
func point(lp uintptr) win.POINT { return win.POINT{X: int32(int16(lp)), Y: int32(int16(lp >> 16))} }
func (a *window) frameHit(p win.POINT) uintptr {
	win.ScreenToClient(a.hwnd, &p)
	x, y := a.dp(p.X), a.dp(p.Y)
	if !win.IsZoomed(a.hwnd) {
		l, r, t, b := x < 5, x >= a.width-5, y < 5, y >= a.height-5
		switch {
		case l && t:
			return win.HTTOPLEFT
		case r && t:
			return win.HTTOPRIGHT
		case l && b:
			return win.HTBOTTOMLEFT
		case r && b:
			return win.HTBOTTOMRIGHT
		case l:
			return win.HTLEFT
		case r:
			return win.HTRIGHT
		case t:
			return win.HTTOP
		case b:
			return win.HTBOTTOM
		}
	}
	if y < 51 && a.hit(x, y) == "" {
		return win.HTCAPTION
	}
	return win.HTCLIENT
}
func windowProc(hwnd win.HWND, msg uint32, wp, lp uintptr) uintptr {
	a := app
	if a.hwnd == 0 {
		a.hwnd = hwnd
	}
	if a.trayMessage(msg, wp, lp) {
		return 0
	}
	switch msg {
	case instanceMessage:
		a.showPanel("")
		return 0
	case win.WM_HOTKEY:
		if a.hotkeyCapture != "" {
			a.cancelHotkeyCapture()
			return 0
		}
		if wp == panelHotkeyID {
			a.showPanel("")
		}
		return 0
	case win.WM_KILLFOCUS:
		a.cancelHotkeyCapture()
	case win.WM_CLOSE:
		a.cancelHotkeyCapture()
		if a.prefs.CloseToTray {
			a.closeToTray()
			return 0
		}
		a.exitApp()
		return 0
	case win.WM_NCCALCSIZE:
		if win.IsZoomed(hwnd) && lp != 0 {
			// Both RECT* and NCCALCSIZE_PARAMS* begin with the proposed
			// outer rectangle in virtual-screen coordinates.
			r := *(**win.RECT)(unsafe.Pointer(&lp))
			*r = win.RECT(workArea(hwnd, r).client(screenRect(*r)))
		}
		return 0
	case win.WM_NCPAINT:
		return 0
	case win.WM_NCACTIVATE, win.WM_ERASEBKGND:
		return 1
	case win.WM_NCHITTEST:
		return a.frameHit(point(lp))
	case win.WM_GETMINMAXINFO:
		// In this message LPARAM is a borrowed MINMAXINFO* for this callback.
		m := *(**win.MINMAXINFO)(unsafe.Pointer(&lp))
		// Windows computes the outer maximized frame for the destination
		// monitor. WM_NCCALCSIZE fits only its client area to the work area.
		m.PtMinTrackSize.X, m.PtMinTrackSize.Y = workArea(hwnd, nil).minimum(a.dpi)
		return 0
	case win.WM_DPICHANGED:
		a.applyDPI(int(uint16(wp)))
		proposed := *(**win.RECT)(unsafe.Pointer(&lp))
		work := workArea(hwnd, proposed)
		r := screenRect(*proposed)
		if !win.IsZoomed(hwnd) {
			r = work.fit(r, a.dpi)
		} else if work.client(r) != work {
			r = work
		}
		win.SetWindowPos(hwnd, 0, r.Left, r.Top, r.width(), r.height(), win.SWP_NOZORDER|win.SWP_NOACTIVATE|win.SWP_FRAMECHANGED)
		a.resize()
		return 0
	case win.WM_SIZE:
		if !win.IsIconic(hwnd) {
			a.trayMinimized = false
			a.resize()
		}
		return 0
	case win.WM_PAINT:
		a.paint()
		return 0
	case win.WM_CTLCOLOREDIT:
		win.SetTextColor(win.HDC(wp), ink.rgb())
		return uintptr(win.GetStockObject(win.WHITE_BRUSH))
	case win.WM_COMMAND:
		if win.HWND(lp) == a.edit {
			switch wp >> 16 {
			case win.EN_CHANGE:
				buf := make([]uint16, 4097)
				win.SendMessage(a.edit, win.WM_GETTEXT, uintptr(len(buf)), ptr(&buf[0]))
				a.query.Text = windows.UTF16ToString(buf)
				a.page = ""
				a.menu = ""
				a.queue()
			case win.EN_SETFOCUS, win.EN_KILLFOCUS:
				a.menu = ""
				a.redraw()
			}
		}
		return 0
	case win.WM_TIMER:
		if wp == timerQuery {
			win.KillTimer(hwnd, timerQuery)
			a.search()
		} else {
			a.retryTray()
			if win.IsWindowVisible(hwnd) && !win.IsIconic(hwnd) {
				a.showSettingsWarning()
			}
			a.update()
		}
		return 0
	case shellReady:
		a.finishLaunch(uint32(wp))
		return 0
	case resultsReady:
		select {
		case ans := <-a.answer:
			if ans.id == a.sequence {
				if ans.err == nil && len(ans.hits) == 0 && a.query.Offset > 0 {
					// The last page disappeared during a live refresh.
					a.query.Offset = 0
					a.newQuery = true
					a.search()
					return 0
				}
				if a.newQuery {
					a.top, a.selected, a.detailTop = 0, 0, 0
				} else {
					old := a.current()
					a.selected, a.top = refreshedPosition(a.hits, ans.hits, a.selected, a.top, a.visible())
					if old == nil || len(ans.hits) == 0 || old.Path != ans.hits[a.selected].Path || old.Location != ans.hits[a.selected].Location {
						a.detailTop = 0
					}
				}
				a.newQuery = false
				a.results = ans
				a.words = index.Keywords(a.query)
				a.redraw()
			}
		default:
		}
		return 0
	case win.WM_MOUSEMOVE:
		p := point(lp)
		hot := a.hit(a.dp(p.X), a.dp(p.Y))
		if hot != a.hot {
			a.hot = hot
			a.redraw()
			track := win.TRACKMOUSEEVENT{DwFlags: win.TME_LEAVE, HwndTrack: hwnd}
			track.CbSize = uint32(unsafe.Sizeof(track))
			win.TrackMouseEvent(&track)
		}
		return 0
	case win.WM_SETCURSOR:
		if uint16(lp) == win.HTCLIENT && a.hot != "" && a.hot != "input" {
			win.SetCursor(win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_HAND)))
			return 1
		}
	case win.WM_MOUSELEAVE:
		a.hot = ""
		a.redraw()
		return 0
	case win.WM_LBUTTONDOWN, win.WM_LBUTTONDBLCLK, win.WM_LBUTTONUP, win.WM_RBUTTONUP:
		p := point(lp)
		id := a.hit(a.dp(p.X), a.dp(p.Y))
		switch msg {
		case win.WM_LBUTTONDOWN:
			if id != "setting:1" {
				a.cancelHotkeyCapture()
			}
			a.pressed = id
			win.SetCapture(hwnd)
		case win.WM_LBUTTONUP:
			win.ReleaseCapture()
			if a.pressed == id {
				a.click(id)
			}
			a.pressed = ""
		case win.WM_LBUTTONDBLCLK:
			// The second click can land on a different row after scrolling
			// or a live refresh. Resolve the item under the pointer again.
			if strings.HasPrefix(id, "row:") && a.menu == "" {
				a.click(id)
				a.open(false)
			}
		case win.WM_RBUTTONUP:
			if strings.HasPrefix(id, "row:") {
				a.click(id)
				a.menu = "actions"
				a.redraw()
			}
		}
		return 0
	case win.WM_MOUSEWHEEL:
		p := point(lp)
		win.ScreenToClient(hwnd, &p)
		if a.dp(p.Y) >= a.height-bottom {
			return 0
		}
		step := -3
		if int16(wp>>16) < 0 {
			step = 3
		}
		if a.page != "" {
			a.scrollPage(step)
		} else if a.dp(p.X) > a.split() {
			a.detailTop = clamp(a.detailTop+step, 0, a.detailMax)
		} else {
			a.top = clamp(a.top+step, 0, len(a.hits)-a.visible())
		}
		a.redraw()
		return 0
	case win.WM_DESTROY:
		a.removeTray()
		unbindDesktop(hwnd, a.service.path)
		_ = changeHotkey(hwnd, a.prefs.Hotkey, "")
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(hwnd, msg, wp, lp)
}
func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
func (a *window) update() {
	st := a.service.snapshot()
	changed := st.revision != a.state.revision
	if changed || st.paused != a.state.paused || st.scanning != a.state.scanning || st.watching != a.state.watching || st.failed != a.state.failed || st.message != a.state.message {
		a.state = st
		if changed && a.page == "issues" {
			a.loadIssues()
		}
		a.redraw()
	}
	if st.revision != a.searchRevision && a.id == a.sequence && win.IsWindowVisible(a.hwnd) &&
		(st.pending == 0 || time.Since(a.lastSearch) >= 500*time.Millisecond) {
		a.search()
	}
	if a.toast != "" && time.Now().After(a.until) {
		a.toast = ""
		a.redraw()
	}
}
func (a *window) queue() {
	a.newQuery = true
	a.sequence++
	if a.cancel != nil {
		a.cancel()
	}
	a.query.Offset = 0
	a.selected = 0
	a.top = 0
	a.detailTop = 0
	win.SetTimer(a.hwnd, timerQuery, 45, 0)
	a.redraw()
}
func (a *window) search() {
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(a.service.ctx)
	a.cancel = cancel
	a.sequence++
	a.lastSearch = time.Now()
	a.searchRevision = a.state.revision
	id, q := a.sequence, a.query
	go func() {
		t := time.Now()
		hits, more, err := index.Search(ctx, a.service.db, q)
		ans := results{id, hits, more, elapsed(t), err}
		if ctx.Err() != nil {
			return
		}
		a.service.logQuery(queryStats{q.Scope, ans.duration, len(hits), more})
		select {
		case a.answer <- ans:
			win.PostMessage(a.hwnd, resultsReady, 0, 0)
		case <-ctx.Done():
		}
	}()
}
func (a *window) ensureSelected() {
	a.top = clamp(a.top, a.selected-a.visible()+1, a.selected)
	a.top = clamp(a.top, 0, len(a.hits)-a.visible())
}
func (a *window) key(k int) bool {
	ctrl := win.GetKeyState(win.VK_CONTROL) < 0
	if ctrl && k == win.VK_OEM_COMMA {
		a.click("preferences")
		return true
	}
	if a.page == "preferences" && a.settingsKey(k) {
		return true
	}
	if (a.page == "help" || a.page == "shortcuts") && (k == win.VK_TAB || k == win.VK_LEFT || k == win.VK_RIGHT) {
		if a.page == "help" {
			a.click("shortcuts")
		} else {
			a.click("help")
		}
		return true
	}
	if ctrl {
		switch k {
		case 'F', 'L', 'K', 'A':
			a.page = ""
			a.menu = ""
			win.SetFocus(a.edit)
			win.SendMessage(a.edit, win.EM_SETSEL, 0, ^uintptr(0))
			a.redraw()
			return true
		case 'C':
			if win.GetFocus() != a.edit {
				a.click("path")
				return true
			}
		case 'V':
			win.SetFocus(a.edit)
			return false
		}
	}
	switch k {
	case win.VK_ESCAPE:
		switch {
		case a.menu != "":
			a.menu = ""
		case a.page != "":
			a.back()
		default:
			a.click("clear")
		}
		a.redraw()
	case win.VK_F1:
		a.click("help")
	case win.VK_F4:
		a.click("preview")
	case win.VK_F5:
		if a.page == "diagnose" {
			a.click("diagnose")
		} else {
			a.click("refresh")
		}
	case win.VK_F12:
		a.click("diagnose")
	case win.VK_RETURN:
		if a.page == "" {
			a.open(ctrl)
		}
	case win.VK_UP, win.VK_DOWN, win.VK_PRIOR, win.VK_NEXT:
		step := 1
		if k == win.VK_PRIOR || k == win.VK_NEXT {
			step = a.visible()
		}
		if k == win.VK_UP || k == win.VK_PRIOR {
			step = -step
		}
		if a.page != "" {
			a.scrollPage(step)
		} else {
			a.selected = clamp(a.selected+step, 0, len(a.hits)-1)
			a.detailTop = 0
			a.ensureSelected()
		}
		a.redraw()
	default:
		if win.GetFocus() != a.edit && !ctrl && k >= 32 && k < 256 && a.page == "" {
			win.SetFocus(a.edit)
			return false
		}
		return false
	}
	return true
}
func (a *window) flash(s string) {
	a.toast = s
	a.until = time.Now().Add(2400 * time.Millisecond)
	a.redraw()
}
func (a *window) copy(value string) {
	data, err := windows.UTF16FromString(value)
	if err != nil || !win.OpenClipboard(a.hwnd) {
		a.flash("无法访问剪贴板")
		return
	}
	defer win.CloseClipboard()
	h := win.GlobalAlloc(win.GMEM_MOVEABLE, uintptr(len(data)*2))
	if h == 0 {
		return
	}
	p := win.GlobalLock(h)
	if p == nil {
		win.GlobalFree(h)
		return
	}
	copy(unsafe.Slice((*uint16)(p), len(data)), data)
	win.GlobalUnlock(h)
	win.EmptyClipboard()
	if win.SetClipboardData(win.CF_UNICODETEXT, win.HANDLE(h)) == 0 {
		win.GlobalFree(h)
		a.flash("复制失败")
		return
	}
	a.flash("已复制")
}
func (a *window) current() *index.Hit {
	if a.selected < 0 || a.selected >= len(a.hits) {
		return nil
	}
	return &a.hits[a.selected]
}
func (a *window) open(folder bool) {
	if a.newQuery {
		return
	}
	if h := a.current(); h != nil {
		if folder {
			a.launch("reveal", h.Path)
		} else {
			a.launch("file", h.Path)
		}
	}
}
func (a *window) loadIssues() {
	a.pageOffset = clamp(a.pageOffset, 0, a.state.issues-a.pageRows())
	list, err := a.service.issues(a.pageOffset, a.pageRows())
	if err != nil {
		a.flash(err.Error())
		return
	}
	a.issues = list
}
func (a *window) scrollPage(step int) {
	total := 0
	switch a.page {
	case "issues":
		total = a.state.issues
	case "roots":
		total = len(a.state.roots)
	case "raw":
		total = strings.Count(a.diagnostic, "\n") + 1
	case "diagnose":
		total = len(a.summary)
	case "help", "shortcuts":
		total = a.guideCount()
	}
	a.pageOffset = clamp(a.pageOffset+step, 0, total-a.pageRows())
	if a.page == "issues" {
		a.loadIssues()
	}
}
func (a *window) diagnose() {
	report := a.service.report()
	report["tray"] = a.trayReport()
	access := accessReport(a.service.path)
	report["access"] = access
	report["desktop"] = map[string]any{"elevated": windows.GetCurrentProcessToken().IsElevated(), "login_start": a.loginStart, "close_to_tray": a.prefs.CloseToTray, "hotkey_enabled": a.prefs.Hotkey != ""}
	report["window"] = map[string]any{"width": a.width, "height": a.height, "scale": float64(a.dpi) / 96, "maximized": win.IsZoomed(a.hwnd), "last_open_win32": a.lastOpenError, "opening": a.opening, "last_open_ms": a.lastOpenMS}
	data, _ := json.MarshalIndent(report, "", "  ")
	a.diagnostic = string(data)
	env := report["runtime"].(map[string]any)
	idx := report["index"].(map[string]any)
	for _, key := range []string{"avg_kib_per_file", "reusable_mib"} {
		if idx[key] == nil {
			idx[key] = "—"
		}
	}
	st := a.state
	trayStatus := "重试中"
	if a.trayActive {
		trayStatus = "已连接"
	}
	user := "普通权限"
	if windows.GetCurrentProcessToken().IsElevated() {
		user = "管理员权限"
	}
	permission := func(v any) string {
		if v == "ok" {
			return "正常"
		}
		if v == "win32_5" {
			return "拒绝访问"
		}
		return fmt.Sprint(v)
	}
	a.summary = []string{
		fmt.Sprintf("构建版本|%s    ·    %s    ·    SQLite %v", version, runtime.Version(), env["sqlite"]),
		fmt.Sprintf("运行环境|%s    ·    托盘%s    ·    缩放 %d%%", user, trayStatus, a.dpi*100/96),
		fmt.Sprintf("写入权限|索引目录 %s    ·    系统临时目录 %s", permission(access["index_dir_add_file"]), permission(access["system_temp_add_file"])),
		fmt.Sprintf("内存占用|%v MiB    ·    峰值 %v MiB    ·    系统可用 %v MiB", env["rss_mib"], env["peak_rss_mib"], env["available_mib"]),
		fmt.Sprintf("文档状态|已索引 %d    ·    待处理 %d    ·    待检查 %d", st.total, st.pending, st.issues),
		fmt.Sprintf("待检查|解析失败 %d    ·    无文字 %d    ·    部分可搜 %d", st.states["error"], st.states["empty"], st.states["partial"]),
		fmt.Sprintf("索引占用|%v MiB    ·    WAL %v MiB    ·    磁盘可用 %v MiB", idx["db_mib"], idx["wal_mib"], idx["disk_free_mib"]),
		fmt.Sprintf("索引空间|每份约 %v KiB    ·    库内可复用 %v MiB", idx["avg_kib_per_file"], idx["reusable_mib"]),
		fmt.Sprintf("文件监听|监听中 %d    ·    不可用 %d    ·    变更队列 %d", st.watching, st.failed, len(a.service.events)),
		fmt.Sprintf("最近查询|%d 条结果    ·    %.2f ms", len(a.hits), a.duration),
	}
	watcher := report["watcher"].(map[string]any)
	runs := watcher["recent_runs"].([]runStats)
	if cur, _ := watcher["current_run"].(*runStats); cur != nil {
		runs = append([]runStats{*cur}, runs...)
	}
	for _, run := range runs {
		if run.Processed > 0 || len(runs) == 1 {
			a.summary = append(a.summary, fmt.Sprintf("索引更新|处理 %d 份    ·    %.2f 秒    ·    扫描 %.2f 秒", run.Processed, run.MS/1000, run.ScanMS/1000))
			break
		}
	}
}
func (a *window) click(id string) {
	defer a.redraw()
	oldMenu := a.menu
	a.menu = ""
	if oldMenu != "" && !strings.HasPrefix(id, "type:") && !strings.HasPrefix(id, "act:") {
		return
	}
	id = strings.TrimPrefix(id, "act:")
	key, arg, _ := strings.Cut(id, ":")
	i, _ := strconv.Atoi(arg)
	switch key {
	case "close":
		win.PostMessage(a.hwnd, win.WM_CLOSE, 0, 0)
	case "min":
		win.ShowWindow(a.hwnd, win.SW_MINIMIZE)
	case "max":
		if win.IsZoomed(a.hwnd) {
			win.ShowWindow(a.hwnd, win.SW_RESTORE)
		} else {
			win.ShowWindow(a.hwnd, win.SW_MAXIMIZE)
		}
	case "back":
		a.back()
	case "input":
		a.page = ""
		win.SetFocus(a.edit)
	case "clear":
		win.SendMessage(a.edit, win.WM_SETTEXT, 0, ptr(str("")))
		win.SetFocus(a.edit)
	case "scope":
		a.query.Scope = arg
		a.queue()
	case "match":
		a.query.MatchAll = i == 1
		a.queue()
	case "formats":
		a.menu = key
	case "type":
		a.query.Ext = types[i].ext
		a.queue()
	case "preview":
		a.preview = !a.preview
	case "prev", "next":
		if a.newQuery {
			return
		}
		if key == "next" && a.more {
			a.query.Offset += a.query.Limit
		} else if key == "prev" && a.query.Offset > 0 {
			a.query.Offset -= a.query.Limit
		} else {
			return
		}
		a.newQuery = true
		a.top = 0
		a.selected = 0
		a.detailTop = 0
		a.search()
	case "row":
		a.selected = i
		a.detailTop = 0
		win.SetFocus(a.hwnd)
	case "open", "folder":
		a.open(key == "folder")
	case "path", "copy":
		if h := a.current(); h != nil {
			v := h.Path
			if key == "copy" {
				v = h.Body
				if h.Location == "文件名" && h.Preview != "" {
					v = h.Preview
				}
			}
			a.copy(v)
		}
	case "plus":
		if folder := chooseFolder(a.hwnd, "选择要建立索引的文档目录"); folder != "" {
			a.service.request("add", folder)
			a.page = ""
			win.SetFocus(a.edit)
		}
	case "remove":
		if i < len(a.state.roots) {
			folder := a.state.roots[i]
			if win.MessageBox(a.hwnd, str("移除此目录的索引？原文件会保留。\n\n"+folder), str(appName), win.MB_YESNO|win.MB_ICONQUESTION) == win.IDYES {
				a.service.request("remove", folder)
				a.pageOffset = 0
			}
		}
	case "issue":
		if i < len(a.issues) {
			a.launch("file", a.issues[i].Path)
		}
	case "root":
		if i < len(a.state.roots) {
			a.launch("directory", a.state.roots[i])
		}
	case "pause", "refresh", "failed", "all":
		a.service.request(key, "")
		if key == "all" || key == "failed" {
			a.page = ""
			a.flash("已加入重试队列")
		}
	case "preferences":
		a.showPanel("preferences")
	case "setting":
		a.changeSetting(i)
	case "sample":
		a.page = ""
		a.query.Scope, a.query.Ext, a.query.MatchAll = "all", "", false
		win.SetFocus(a.edit)
		win.SendMessage(a.edit, win.WM_SETTEXT, 0, ptr(str(examples[i].query)))
		win.SendMessage(a.edit, win.EM_SETSEL, ^uintptr(0), ^uintptr(0))
	case "help", "shortcuts", "roots", "diagnose", "raw", "issues":
		if key == "diagnose" && a.page != "diagnose" && a.page != "raw" {
			a.diagnosticParent = ""
			if a.page == "preferences" {
				a.diagnosticParent = "preferences"
			}
		}
		a.page = key
		a.pageOffset = 0
		win.SetFocus(a.hwnd)
		if key == "issues" {
			a.loadIssues()
		}
		if key == "diagnose" {
			a.diagnose()
		}
	case "report":
		a.copy(a.diagnostic)
	case "export":
		folder := chooseFolder(a.hwnd, "选择诊断报告保存目录")
		if folder != "" {
			path := filepath.Join(folder, time.Now().Format("SuSearch-20060102-150405.json"))
			if err := os.WriteFile(path, []byte(a.diagnostic), 0600); err != nil {
				a.flash(err.Error())
			} else {
				a.flash("已导出 " + filepath.Base(path))
			}
		}
	case "up":
		a.scrollPage(-a.pageRows())
	case "down":
		a.scrollPage(a.pageRows())
	}
}
