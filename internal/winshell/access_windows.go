package winshell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// OPEN_EXISTING checks the requested access without writing the file or
// creating a probe in the system TEMP directory.
func checkAccess(path string, access uint32) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	return windows.CloseHandle(h)
}

func ExistingIndexAccess(db string) error {
	// A writable directory doesn't imply a writable database or WAL, e.g.
	// when an earlier copy ran as a different user.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := checkAccess(db+suffix, windows.GENERIC_READ|windows.GENERIC_WRITE)
		if err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return &os.PathError{Op: "open", Path: db + suffix, Err: err}
		}
	}
	return nil
}

// Only a manual GUI launch with a confirmed access error reaches this prompt.
// A normal user can keep running unelevated by selecting another index folder.
func OfferElevation(exe, db string) bool {
	if windows.GetCurrentProcessToken().IsElevated() {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if win.OleInitialize() >= 0 {
		defer win.OleUninitialize()
	}
	msg := "当前用户无法写入索引。\n" + db + "\n\n是否以管理员权限重新启动？\n选「否」可另选可写目录，选「取消」退出。"
	switch win.MessageBox(0, str(msg), str(appName), win.MB_YESNOCANCEL|win.MB_ICONWARNING|win.MB_DEFBUTTON2) {
	case win.IDNO:
		return false
	case win.IDYES:
		info := shellExecuteInfo{mask: 0x100 | 0x400, verb: str("runas"), file: str(exe), parameters: str("--db " + windows.EscapeArg(db) + " gui"), directory: str(filepath.Dir(exe)), show: win.SW_SHOWNORMAL}
		info.size = uint32(unsafe.Sizeof(info))
		ok, _, err := executeItem.Call(uintptr(unsafe.Pointer(&info)))
		runtime.KeepAlive(&info)
		if ok == 0 {
			if !errors.Is(err, windows.ERROR_CANCELLED) {
				win.MessageBox(0, str("无法请求管理员权限，"+err.Error()), str(appName), win.MB_ICONERROR)
			}
			return false
		}
	}
	return true
}

func accessStatus(err error) string {
	if err == nil {
		return "ok"
	}
	var code syscall.Errno
	if errors.As(err, &code) {
		return fmt.Sprintf("win32_%d", code)
	}
	return "unknown"
}

func AccessReport(db string) map[string]any {
	env := map[string]any{"sqlite_temp": "index_directory"}
	exe, err := os.Executable()
	if err == nil {
		err = checkAccess(exe, windows.FILE_READ_ATTRIBUTES)
	}
	env["executable"] = accessStatus(err)
	if err == nil {
		err = checkAccess(exe+":Zone.Identifier", windows.GENERIC_READ)
		switch {
		case err == nil:
			env["zone_identifier"] = "present"
		case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
			env["zone_identifier"] = "absent"
		default:
			env["zone_identifier"] = accessStatus(err)
		}
	}
	const addFile = 0x0002 // FILE_ADD_FILE for a directory.
	env["index_dir_add_file"] = accessStatus(checkAccess(filepath.Dir(db), addFile))
	env["system_temp_add_file"] = accessStatus(checkAccess(os.TempDir(), addFile))
	for name, suffix := range map[string]string{"database": "", "wal": "-wal", "shm": "-shm"} {
		err := checkAccess(db+suffix, windows.GENERIC_READ|windows.GENERIC_WRITE)
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			env[name] = "absent"
		} else {
			env[name] = accessStatus(err)
		}
	}
	if path, e := startupLink(false); e == nil {
		env["startup_dir_add_file"] = accessStatus(checkAccess(filepath.Dir(path), addFile))
	} else {
		env["startup_dir_add_file"] = accessStatus(e)
	}
	return env
}
