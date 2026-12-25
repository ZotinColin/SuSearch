package desktop

import (
	"fmt"
	"syscall"
	"time"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/winshell"
	"golang.org/x/sys/windows"
)

func (a *window) launch(kind, path string) {
	if !a.beginLaunch(action{kind, path}, time.Now()) {
		if !a.opening {
			a.flash("已发送打开请求")
		}
		return
	}
	a.toast = ""
	a.redraw()
	hwnd, ctx := a.hwnd, a.service.Context()
	go func() {
		code := winshell.RunShell(ctx, kind, path)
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
