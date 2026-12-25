package desktop

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/agent"
	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/index"
	"github.com/wlyzqm/SuSearch/internal/release"
	"github.com/wlyzqm/SuSearch/internal/winshell"
	"golang.org/x/sys/windows"
)

const (
	version      = release.Version
	appName      = "SuSearch"
	timerQuery   = 1
	timerState   = 2
	resultsReady = win.WM_APP + 8
	shellReady   = win.WM_APP + 9
	pageReady    = win.WM_APP + 13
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
	hwnd, edit       win.HWND
	service          *catalog.Service
	state            catalog.Status
	width, height    int
	buffer           win.HBITMAP
	bufferW, bufferH int32
	editHeight       int32
	answer           chan results
	cancel           context.CancelFunc
	sequence         int
	newQuery         bool
	searchRevision   int64
	query            index.Query
	results
	words                               []string
	preview                             bool
	selected, top, detailTop, detailMax int
	page, menu                          string
	pageOffset                          int
	readingPage                         chan pageData
	indexSize                           float64
	issues                              []catalog.Issue
	issueOffset                         int
	diagnostic                          string
	lastOpenError                       uint32
	launchState
	prefs    preferences
	mcp      *agent.Server
	mcpFocus int
	typePicker
	trayState
	autoStart        bool
	lowIL            bool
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

func Alert(msg string) { win.MessageBox(0, str(msg), str(appName), win.MB_ICONERROR) }
func chooseFolder(owner win.HWND, title string) string {
	var name [260]uint16
	cfg := win.BROWSEINFO{HwndOwner: owner, PszDisplayName: &name[0], LpszTitle: str(title), UlFlags: 0x51}
	// The modal dialog pumps messages and can call back into Go while it
	// holds the address of both the structure and the display name buffer.
	var pins runtime.Pinner
	defer pins.Unpin()
	pins.Pin(&cfg)
	pins.Pin(cfg.PszDisplayName)
	pins.Pin(cfg.LpszTitle)
	id := win.SHBrowseForFolder(&cfg)
	if id == 0 {
		return ""
	}
	defer win.CoTaskMemFree(id)
	var path [260]uint16
	pins.Pin(&path[0])
	if !win.SHGetPathFromIDList(id, &path[0]) {
		return ""
	}
	return windows.UTF16ToString(path[:])
}
func AlternateFolder() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if win.OleInitialize() >= 0 {
		defer win.OleUninitialize()
	}
	return chooseFolder(0, "程序目录无法写入，请选择本次存放索引的文件夹")
}
func Run(s *catalog.Service, startHidden bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if win.OleInitialize() >= 0 {
		defer win.OleUninitialize()
	}
	class := str("SuSearch.Main")
	instance := win.GetModuleHandle(nil)
	icon := resourceIcon(instance, 1)
	wc := win.WNDCLASSEX{Style: win.CS_DBLCLKS, LpfnWndProc: syscall.NewCallback(windowProc), HInstance: instance, HIcon: icon, HIconSm: icon, HCursor: systemCursor(win.IDC_ARROW), LpszClassName: class}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return errors.New("无法注册窗口")
	}
	dc := win.GetDC(0)
	dpi := int(win.GetDeviceCaps(dc, win.LOGPIXELSX))
	win.ReleaseDC(0, dc)
	a := &window{canvas: canvas{dpi: max(96, dpi), fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}, service: s, answer: make(chan results, 2), preview: true, query: index.Query{Scope: "all", Limit: 100}}
	app = a
	defer func() { a.mcp.Close() }()
	defer a.release()
	defer a.dropBuffer()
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
	sendText(a.edit, win.EM_SETCUEBANNER, 1, str("搜索文件名或正文"))
	a.resize()
	winshell.BindDesktop(a.hwnd, s.Path())
	a.loginStart = startHidden
	a.lowIL = winshell.LowIntegrity()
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
	a.state = s.Snapshot()
	a.search()
	// GetMessage can dispatch synchronous messages before it writes msg.
	// A Go callback may grow or shrink the goroutine stack in the meantime.
	var msg win.MSG
	var pin runtime.Pinner
	pin.Pin(&msg)
	defer pin.Unpin()
	var status win.BOOL
	for {
		status = win.GetMessage(&msg, 0, 0, 0)
		if status <= 0 {
			break
		}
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
	if status < 0 {
		return errors.New("无法读取窗口消息")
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
func (a *window) dropBuffer() {
	if a.buffer != 0 && a.dc == 0 {
		win.DeleteObject(win.HGDIOBJ(a.buffer))
		a.buffer = 0
	}
}
func (a *window) paint() {
	var ps win.PAINTSTRUCT
	var pin runtime.Pinner
	pin.Pin(&ps)
	defer pin.Unpin()
	dc := win.BeginPaint(a.hwnd, &ps)
	defer win.EndPaint(a.hwnd, &ps)
	if dc == 0 || a.dc != 0 || a.width < 100 || a.height < 100 {
		return
	}
	var client win.RECT
	if !win.GetClientRect(a.hwnd, &client) || client.Right <= 0 || client.Bottom <= 0 {
		return
	}
	w, h := client.Right, client.Bottom
	// Keep one surface across repaints, including maximize/restore cycles.
	// Release the previous allocation before growing it. With little GDI
	// memory we can still render directly to the paint DC.
	if a.buffer == 0 || w > a.bufferW || h > a.bufferH {
		a.dropBuffer()
		a.buffer = win.CreateCompatibleBitmap(dc, w, h)
		a.bufferW, a.bufferH = w, h
	}
	a.dc = dc
	defer func() { a.dc = 0 }()
	if a.buffer != 0 {
		if off := win.CreateCompatibleDC(dc); off != 0 {
			defer win.DeleteDC(off)
			if old := win.SelectObject(off, win.HGDIOBJ(a.buffer)); old != 0 {
				defer win.SelectObject(off, old)
				a.dc = off
			}
		}
	}
	win.SetBkMode(a.dc, win.TRANSPARENT)
	win.SelectObject(a.dc, win.GetStockObject(win.NULL_PEN))
	a.targets = a.targets[:0]
	a.layout()
	// Rounding a physical extent to logical units and back can move the
	// last border by one pixel on displays with fractional scaling.
	if a.px(a.width) != w || a.px(a.height) != h {
		frameRect.Call(uintptr(a.dc), uintptr(unsafe.Pointer(&client)), uintptr(a.brushes[border]))
	}
	if a.dc != dc {
		win.BitBlt(dc, 0, 0, w, h, a.dc, 0, 0, win.SRCCOPY)
	}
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
	case winshell.InstanceMessage:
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
		if win.IsIconic(hwnd) {
			a.dropBuffer()
		} else {
			a.resize()
		}
		return 0
	case win.WM_SHOWWINDOW:
		if wp == 0 {
			a.dropBuffer()
		}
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
				sendText(a.edit, win.WM_GETTEXT, uintptr(len(buf)), &buf[0])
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
	case pageReady:
		a.receivePage()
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
			win.SetCursor(systemCursor(win.IDC_HAND))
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
		winshell.UnbindDesktop(hwnd, a.service.Path())
		_ = changeHotkey(hwnd, a.prefs.Hotkey, "")
		win.PostQuitMessage(0)
		return 0
	}
	return win.DefWindowProc(hwnd, msg, wp, lp)
}
func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }
func (a *window) update() {
	st := a.service.Snapshot()
	changed := st.Revision != a.state.Revision
	if changed || st.Paused != a.state.Paused || st.Scanning != a.state.Scanning || st.Removing != a.state.Removing || st.Watching != a.state.Watching || st.Failed != a.state.Failed || st.Message != a.state.Message {
		a.state = st
		if changed && (a.page == "issues" || a.page == "roots") {
			a.readPage()
		}
		a.redraw()
	}
	if a.page == "" && st.Revision != a.searchRevision && a.id == a.sequence && win.IsWindowVisible(a.hwnd) && !win.IsIconic(a.hwnd) &&
		(st.Pending == 0 || time.Since(a.lastSearch) >= 500*time.Millisecond) {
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
	ctx, cancel := context.WithCancel(a.service.Context())
	a.cancel = cancel
	a.sequence++
	a.lastSearch = time.Now()
	a.searchRevision = a.state.Revision
	id, q := a.sequence, a.query
	go func() {
		t := time.Now()
		hits, more, err := a.service.Search(ctx, q)
		ans := results{id, hits, more, float64(time.Since(t).Microseconds()) / 1000, err}
		if ctx.Err() != nil {
			return
		}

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
func (a *window) scrollPage(step int) {
	total := 0
	switch a.page {
	case "issues":
		total = a.state.Issues
	case "roots":
		total = len(a.state.Roots)
	case "raw":
		total = strings.Count(a.diagnostic, "\n") + 1
	case "diagnose":
		total = len(a.summary)
	case "help", "shortcuts":
		total = a.guideCount()
	}
	a.pageOffset = clamp(a.pageOffset+step, 0, total-a.pageRows())
	if a.page == "issues" {
		a.readPage()
	}
}
