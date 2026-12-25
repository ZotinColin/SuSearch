package main

import (
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	trayCallback = win.WM_APP + 10
	trayIconID   = 1
)

// Registered on the UI thread only. CLI and parser processes have no tray.
var taskbarCreated uint32

func (a *window) trayData() win.NOTIFYICONDATA {
	var data win.NOTIFYICONDATA
	data.CbSize = uint32(unsafe.Sizeof(data))
	data.HWnd, data.UID = a.hwnd, trayIconID
	return data
}

func (a *window) installTray() bool {
	if taskbarCreated == 0 {
		taskbarCreated = win.RegisterWindowMessage(str("TaskbarCreated"))
	}
	data := a.trayData()
	data.UFlags = win.NIF_MESSAGE | win.NIF_ICON | win.NIF_TIP | win.NIF_SHOWTIP
	data.UCallbackMessage = trayCallback
	// LR_SHARED keeps ownership of the application icon with the module.
	data.HIcon = win.HICON(win.LoadImage(win.GetModuleHandle(nil), win.MAKEINTRESOURCE(1),
		win.IMAGE_ICON, win.GetSystemMetrics(win.SM_CXSMICON), win.GetSystemMetrics(win.SM_CYSMICON), win.LR_SHARED))
	copy(data.SzTip[:], windows.StringToUTF16(appName))
	// Explorer can also broadcast TaskbarCreated after a DPI change when
	// the icon is still present. Refresh it in place in that case.
	a.trayActive = data.HIcon != 0 && (a.trayActive && win.Shell_NotifyIcon(win.NIM_MODIFY, &data) ||
		win.Shell_NotifyIcon(win.NIM_ADD, &data))
	if a.trayActive {
		data.UVersion = win.NOTIFYICON_VERSION_4
		win.Shell_NotifyIcon(win.NIM_SETVERSION, &data)
	}
	return a.trayActive
}

func (a *window) removeTray() {
	if a.trayActive {
		data := a.trayData()
		a.trayActive = false
		win.Shell_NotifyIcon(win.NIM_DELETE, &data)
	}
}

func (a *window) trayMessage(msg uint32, wp, lp uintptr) bool {
	if taskbarCreated != 0 && msg == taskbarCreated {
		if a.hwnd != 0 && a.edit != 0 && !a.installTray() && !win.IsWindowVisible(a.hwnd) {
			// Keep the app reachable if the replacement shell has no tray.
			a.showPanel("")
		}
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
		win.Shell_NotifyIcon(win.NIM_SETFOCUS, &data)
	}
}
