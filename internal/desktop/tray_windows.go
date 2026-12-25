package desktop

import (
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/winshell"
	"golang.org/x/sys/windows"
)

const (
	trayCallback = win.WM_APP + 10
	trayIconID   = 1
)

var notifyIconW = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
var user32 = windows.NewLazySystemDLL("user32.dll")
var loadIconW = user32.NewProc("LoadIconW")
var loadImageW = user32.NewProc("LoadImageW")
var loadCursorW = user32.NewProc("LoadCursorW")

// Resource IDs are integers, even when the Windows API also accepts a string.
func resourceIcon(instance win.HINSTANCE, id uintptr) win.HICON {
	h, _, _ := loadIconW.Call(uintptr(instance), id)
	return win.HICON(h)
}

func systemCursor(id uintptr) win.HCURSOR {
	h, _, _ := loadCursorW.Call(0, id)
	return win.HCURSOR(h)
}

// lxn/win includes the full Unicode structure through hBalloonIcon. Its
// convenience wrapper discards the Win32 error, which we need for diagnostics.
func notifyTray(verb uint32, data *win.NOTIFYICONDATA) (bool, int) {
	ok, _, err := notifyIconW.Call(uintptr(verb), uintptr(unsafe.Pointer(data)))
	if ok != 0 {
		return true, 0
	}
	return false, winshell.ShellCode(err)
}

func (a *window) trayData() win.NOTIFYICONDATA {
	var data win.NOTIFYICONDATA
	data.CbSize = uint32(unsafe.Sizeof(data))
	data.HWnd, data.UID = a.hwnd, trayIconID
	return data
}

func loadTrayIcon() (win.HICON, string) {
	// Shared handles are owned by the module, including the system fallback.
	instance := win.GetModuleHandle(nil)
	h, _, _ := loadImageW.Call(uintptr(instance), 1, win.IMAGE_ICON,
		uintptr(win.GetSystemMetrics(win.SM_CXSMICON)), uintptr(win.GetSystemMetrics(win.SM_CYSMICON)), win.LR_SHARED)
	icon := win.HICON(h)
	if icon != 0 {
		return icon, "resource_small"
	}
	if icon = resourceIcon(instance, 1); icon != 0 {
		return icon, "resource"
	}
	return resourceIcon(0, win.IDI_APPLICATION), "system"
}

func (a *window) installTray() bool {
	if a.taskbarCreated == 0 {
		a.taskbarCreated = win.RegisterWindowMessage(str("TaskbarCreated"))
	}
	a.trayAttempts++
	data := a.trayData()
	data.UFlags = win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP | win.NIF_SHOWTIP
	data.UCallbackMessage = trayCallback
	data.HIcon, a.traySource = loadTrayIcon()
	if data.HIcon == 0 {
		a.trayUnavailable(time.Now(), "load_icon", 0)
		return false
	}
	copy(data.SzTip[:], windows.StringToUTF16(appName))
	// A restarted shell needs ADD. A DPI change or a previous timeout can
	// leave the same (HWND, ID) registered, in which case MODIFY recovers it.
	if a.trayActive {
		if ok, _ := notifyTray(win.NIM_MODIFY, &data); ok {
			return true
		}
	}
	ok, code := notifyTray(win.NIM_ADD, &data)
	if !ok && !a.trayActive {
		ok, _ = notifyTray(win.NIM_MODIFY, &data)
	}
	if !ok {
		a.trayUnavailable(time.Now(), "add", code)
		return false
	}
	a.trayReady()
	data.UVersion = win.NOTIFYICON_VERSION_4
	if a.trayVersion4, code = notifyTray(win.NIM_SETVERSION, &data); !a.trayVersion4 {
		// Older shells still support the original button callbacks.
		a.trayLastFailure, a.trayLastError = "set_version", code
	}
	return true
}

func (a *window) closeToTray() {
	// Another launch and the registered hotkey both reach a hidden HWND.
	// Keep the close action independent of Explorer availability.
	win.ShowWindow(a.hwnd, win.SW_HIDE)
}

func (a *window) retryTray() {
	if !a.trayRetryAt.IsZero() && !time.Now().Before(a.trayRetryAt) {
		a.installTray()
		a.redraw()
	}
}

func (a *window) trayReport() map[string]any {
	return map[string]any{
		"active": a.trayActive, "version4": a.trayVersion4, "icon": a.traySource,
		"attempts": a.trayAttempts, "consecutive_failures": a.trayFailures,
		"last_failure": a.trayLastFailure, "last_win32": a.trayLastError,
		"retry_in_ms":    max(0, time.Until(a.trayRetryAt).Milliseconds()),
		"taskbar_events": a.taskbarEvents,
		"notify_bytes":   unsafe.Sizeof(win.NOTIFYICONDATA{}),
		"elevated":       windows.GetCurrentProcessToken().IsElevated(),
	}
}

func (a *window) removeTray() {
	a.taskbarCreated, a.trayRetryAt = 0, time.Time{}
	if a.trayActive {
		data := a.trayData()
		a.trayActive = false
		notifyTray(win.NIM_DELETE, &data)
	}
}

func (a *window) trayMessage(msg uint32, wp, lp uintptr) bool {
	if a.taskbarCreated != 0 && msg == a.taskbarCreated {
		a.taskbarEvents++
		a.installTray()
		a.redraw()
		return true
	}
	if msg != trayCallback || !a.trayActive {
		return false
	}
	// Version 4 packs the ID and event into LPARAM. Older shells deliver
	// the ID in WPARAM and send the original button messages instead.
	id, event := uint16(lp>>16), uint16(lp)
	if id == 0 && wp == trayIconID {
		switch event {
		case win.WM_LBUTTONUP:
			event = win.NIN_SELECT
		case win.WM_RBUTTONUP:
			event = win.WM_CONTEXTMENU
		}
	} else if id != trayIconID {
		return false
	}
	switch event {
	case win.NIN_SELECT, win.NIN_KEYSELECT:
		a.showPanel("")
	case win.WM_CONTEXTMENU:
		a.trayMenu()
	}
	return true
}

func (a *window) trayMenu() {
	var cursor win.POINT
	if !win.GetCursorPos(&cursor) {
		return
	}
	menu := win.CreatePopupMenu()
	if menu == 0 {
		return
	}
	defer win.DestroyMenu(menu)
	const (
		open = iota + 1
		settings
		quit
	)
	for i, entry := range []struct {
		id    uint32
		title string
	}{{open, "打开 " + appName}, {settings, "设置"}, {}, {quit, "退出"}} {
		var item win.MENUITEMINFO
		item.CbSize = uint32(unsafe.Sizeof(item))
		if entry.id == 0 {
			item.FMask, item.FType = win.MIIM_FTYPE, win.MFT_SEPARATOR
		} else {
			item.FMask, item.WID, item.DwTypeData = win.MIIM_ID|win.MIIM_STRING, entry.id, str(entry.title)
		}
		if !win.InsertMenuItem(menu, uint32(i), true, &item) {
			return
		}
	}
	win.SetMenuDefaultItem(menu, open, false)
	// The foreground handoff lets clicks outside the menu dismiss it and
	// the null message ensures a second right-click opens it again.
	win.SetForegroundWindow(a.hwnd)
	cmd := win.TrackPopupMenu(menu, win.TPM_RIGHTBUTTON|win.TPM_RETURNCMD|win.TPM_NONOTIFY, cursor.X, cursor.Y, 0, a.hwnd, nil)
	win.PostMessage(a.hwnd, win.WM_NULL, 0, 0)
	switch cmd {
	case open:
		a.showPanel("")
	case settings:
		a.showPanel("preferences")
	case quit:
		a.exitApp()
	case 0:
		data := a.trayData()
		notifyTray(win.NIM_SETFOCUS, &data)
	}
}
