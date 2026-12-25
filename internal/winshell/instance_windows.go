package winshell

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const InstanceMessage = win.WM_APP + 12

var (
	instanceAPI       = windows.NewLazySystemDLL("user32.dll")
	findDesktopWindow = instanceAPI.NewProc("FindWindowExW")
	setDesktopProp    = instanceAPI.NewProc("SetPropW")
	getDesktopProp    = instanceAPI.NewProc("GetPropW")
	removeDesktopProp = instanceAPI.NewProc("RemovePropW")
	allowDesktopFocus = instanceAPI.NewProc("AllowSetForegroundWindow")
)

// The database may not exist yet. Resolve the directory junction independently
// so the first and subsequent launches use the same per-session identity.
func desktopID(dbPath string) string {
	path := filepath.Clean(dbPath)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	} else if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		path = filepath.Join(dir, filepath.Base(path))
	}
	return fmt.Sprintf("SuSearch.Index.%x", sha256.Sum256([]byte(strings.ToUpper(path))))
}

func BindDesktop(hwnd win.HWND, dbPath string) {
	key, _ := windows.UTF16PtrFromString(desktopID(dbPath))
	setDesktopProp.Call(uintptr(hwnd), uintptr(unsafe.Pointer(key)), 1)
}

func UnbindDesktop(hwnd win.HWND, dbPath string) {
	key, _ := windows.UTF16PtrFromString(desktopID(dbPath))
	removeDesktopProp.Call(uintptr(hwnd), uintptr(unsafe.Pointer(key)))
}

func wakeDesktop(key *uint16) bool {
	class, _ := windows.UTF16PtrFromString("SuSearch.Main")
	var hwnd uintptr
	for {
		hwnd, _, _ = findDesktopWindow.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return false
		}
		if mark, _, _ := getDesktopProp.Call(hwnd, uintptr(unsafe.Pointer(key))); mark == 0 {
			continue
		}
		var pid uint32
		if win.GetWindowThreadProcessId(win.HWND(hwnd), &pid) != 0 {
			allowDesktopFocus.Call(uintptr(pid))
		}
		return win.PostMessage(win.HWND(hwnd), InstanceMessage, 0, 0) != 0
	}
}

func AcquireDesktop(dbPath string, activate bool) (release func(), existing bool, err error) {
	id := desktopID(dbPath)
	name, _ := windows.UTF16PtrFromString("Local\\" + id)
	key, _ := windows.UTF16PtrFromString(id)
	deadline := time.Now().Add(3 * time.Second)
	for {
		// The handle's lifetime holds the name. No thread ownership is needed,
		// so shutdown can run on any Go thread and crashes release the name.
		h, err := windows.CreateMutexEx(nil, name, 0, windows.SYNCHRONIZE)
		if err == nil {
			return func() { windows.CloseHandle(h) }, false, nil
		}
		if err != windows.ERROR_ALREADY_EXISTS {
			return nil, false, fmt.Errorf("无法检查 SuSearch 实例（%w）", err)
		}
		windows.CloseHandle(h)
		if !activate || wakeDesktop(key) {
			return nil, true, nil
		}
		// A concurrent launch may still be opening the DB before binding its
		// window, or closing it. Retry acquisition as well as notification.
		if time.Now().After(deadline) {
			return nil, true, errors.New("此索引已由另一个 SuSearch 窗口打开，暂时无法唤醒")
		}
		time.Sleep(60 * time.Millisecond)
	}
}
