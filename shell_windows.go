package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var (
	shell32     = windows.NewLazySystemDLL("shell32.dll")
	executeItem = shell32.NewProc("ShellExecuteExW")
	selectItem  = shell32.NewProc("SHOpenFolderAndSelectItems")
	openWith    = shell32.NewProc("SHOpenWithDialog")
)

// SHELLEXECUTEINFOW. Leave lpVerb unset to use the user's default action.
type shellExecuteInfo struct {
	size, mask                        uint32
	owner                             win.HWND
	verb, file, parameters, directory *uint16
	show                              int32
	instance, idList                  uintptr
	class                             *uint16
	classKey                          uintptr
	hotKey                            uint32
	icon, process                     uintptr
}

func openDocument(path string) error {
	const noAsync, noUI = 0x100, 0x400
	info := shellExecuteInfo{mask: noAsync | noUI, file: str(path), directory: str(filepath.Dir(path)), show: win.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, err := executeItem.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	if ok != 0 {
		return nil
	}
	if errors.Is(err, windows.ERROR_NO_ASSOCIATION) || info.instance == 31 { // SE_ERR_NOASSOC
		// OAIF_EXEC opens the document with the application chosen by the user.
		args := struct {
			file, class *uint16
			flags       uint32
		}{file: info.file, flags: 4}
		hr, _, _ := openWith.Call(0, uintptr(unsafe.Pointer(&args)))
		runtime.KeepAlive(&args)
		if int32(hr) >= 0 {
			return nil
		}
		if uint32(hr) == 0x800704c7 {
			return windows.ERROR_CANCELLED
		}
		return windows.ERROR_NO_ASSOCIATION
	}
	return err
}

func revealDocument(path string) error {
	// A fully qualified item with cidl=0 asks Explorer to select the file.
	var item uintptr
	if win.SHParseDisplayName(str(path), 0, &item, 0, nil) >= 0 && item != 0 {
		defer win.CoTaskMemFree(item)
		hr, _, _ := selectItem.Call(item, 0, 0, 0)
		if int32(hr) >= 0 {
			return nil
		}
	}
	// The result may have disappeared since the last index notification.
	return openDirectory(filepath.Dir(path))
}

func openDirectory(path string) error {
	if st, err := os.Stat(path); err != nil {
		return err
	} else if !st.IsDir() {
		return windows.ERROR_DIRECTORY
	}
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(root, "explorer.exe"), path)
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func shellCode(err error) int {
	if err == nil {
		return 0
	}
	var code syscall.Errno
	if errors.As(err, &code) {
		return int(code)
	}
	return int(windows.ERROR_GEN_FAILURE)
}

// Run Shell extensions outside the index/UI process on their own STA thread.
// This entry point never opens the database or changes the caller's TEMP.
func shellRequest(kind, path string) int {
	if !filepath.IsAbs(path) {
		return int(windows.ERROR_INVALID_PARAMETER)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win.OleInitialize()
	defer win.OleUninitialize()
	switch kind {
	case "directory":
		return shellCode(openDirectory(path))
	case "reveal":
		return shellCode(revealDocument(path))
	case "file":
		info, err := os.Stat(path)
		if err != nil {
			return shellCode(err)
		}
		if !info.Mode().IsRegular() || !eligible(path) {
			return int(windows.ERROR_INVALID_PARAMETER)
		}
		return shellCode(openDocument(path))
	}
	return int(windows.ERROR_INVALID_PARAMETER)
}

func runShell(ctx context.Context, kind, path string) int {
	exe, err := os.Executable()
	if err != nil {
		return shellCode(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--shell", kind, path)
	cmd.Dir = filepath.Dir(exe)
	err = cmd.Run()
	if ctx.Err() != nil {
		return int(windows.ERROR_TIMEOUT)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return shellCode(err)
}

func (a *window) launch(kind, path string) {
	if !a.beginLaunch(action{kind, path}, time.Now()) {
		if !a.opening {
			a.flash("已发送打开请求")
		}
		return
	}
	a.toast = ""
	a.redraw()
	hwnd, ctx := a.hwnd, a.service.ctx
	go func() {
		code := runShell(ctx, kind, path)
		if ctx.Err() == nil {
			win.PostMessage(hwnd, shellReady, uintptr(code), 0)
		}
	}()
}

func (a *window) finishLaunch(code uint32) {
	if !a.opening {
		return
	}
	a.endLaunch(time.Now(), code == 0)
	a.redraw()
	switch syscall.Errno(code) {
	case 0:
		a.flash("已发送打开请求")
	case windows.ERROR_CANCELLED:
		a.flash("已取消打开")
	default:
		a.lastOpenError = code
		kind := "所在目录"
		if a.request.kind == "file" {
			kind = "文件"
		}
		detail := fmt.Sprintf("%s（Win32 %d）", syscall.Errno(code).Error(), code)
		if code >= 0x80000000 {
			detail = fmt.Sprintf("启动进程异常退出（0x%08X）", code)
		}
		win.MessageBox(a.hwnd, str("无法打开"+kind+"\n"+detail), str(appName), win.MB_ICONERROR)
	}
}
