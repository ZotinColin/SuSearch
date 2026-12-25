package winshell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The UI thread already owns an OLE apartment. Use the user's Startup
// folder, including any redirected location, without requiring HKCU writes.
func startupLink(create bool) (string, error) {
	flags := uint32(windows.KF_FLAG_DONT_VERIFY)
	if create {
		flags = windows.KF_FLAG_CREATE
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Startup, flags)
	if err != nil {
		return "", fmt.Errorf("无法访问当前用户的启动文件夹，%w", err)
	}
	return filepath.Join(dir, "SuSearch.lnk"), nil
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

type startupAction int

const (
	readStartup startupAction = iota
	addStartup
	removeStartup
)

// A user may have permission for their Run key but not their Startup folder.
// Only touch an existing key, and only our own exact executable and arguments.
func registeredStartup(exe, db string, action startupAction) (bool, error) {
	mode := uint32(registry.QUERY_VALUE)
	if action != readStartup {
		mode |= registry.SET_VALUE
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, mode)
	if action == readStartup && (errors.Is(err, registry.ErrNotExist) || errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	return startupValue(k, `"`+exe+`" `+loginArgs(exe, db), action)
}

type startupRegistry interface {
	GetStringValue(string) (string, uint32, error)
	SetStringValue(string, string) error
	DeleteValue(string) error
}

func startupValue(k startupRegistry, command string, action startupAction) (bool, error) {
	const name = "SuSearch"
	v, kind, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		if action != addStartup {
			return false, nil
		}
		if len(windows.StringToUTF16(command)) > 260 {
			return false, errors.New("自启动命令过长，请缩短程序或索引路径")
		}
		if err := k.SetStringValue(name, command); err != nil {
			return false, err
		}
		v, kind, err = k.GetStringValue(name)
	}
	if err != nil {
		return false, err
	}
	if kind != registry.SZ || !strings.EqualFold(v, command) {
		if action == addStartup {
			return false, errors.New("已有其他 SuSearch 启动项，请先在原程序中关闭")
		}
		return false, nil
	}
	if action == removeStartup {
		return false, k.DeleteValue(name)
	}
	return true, nil
}

func StartupEnabled(db string) (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	if active, err := registeredStartup(exe, db, readStartup); err != nil || active {
		return active, err
	}
	path, err := startupLink(false)
	if err != nil {
		return false, err
	}
	return startupLinkState(path, exe, db)
}

func SetStartup(db string, enabled bool) error {
	if LowIntegrity() {
		return errors.New("当前进程处于低完整性，无法安全更改登录启动项。\n\n请退出 SuSearch，把可信的 EXE 复制到工作区外新建的个人文件夹，再双击运行。可按 F12 检查完整性级别。")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	active, err := registeredStartup(exe, db, readStartup)
	if err != nil {
		return fmt.Errorf("无法读取启动项，%w", err)
	}
	if active {
		if enabled {
			return nil
		}
		if _, err = registeredStartup(exe, db, removeStartup); err != nil {
			return fmt.Errorf("无法移除已有的 SuSearch 启动项，请在 Windows「启动应用」中停用。\n%w", err)
		}
		return nil
	}
	path, err := startupLink(enabled)
	if err == nil {
		err = updateStartupLink(path, exe, db, enabled)
	}
	if enabled && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if _, e := registeredStartup(exe, db, addStartup); e != nil {
			return fmt.Errorf("启动文件夹拒绝访问，当前用户启动项也无法写入。\n%w\n可按 F12 检查登录自启权限。", e)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("无法更新当前用户的启动快捷方式。\n%w", err)
	}
	return nil
}

func loginArgs(exe, db string) string {
	if strings.EqualFold(filepath.Clean(db), filepath.Join(filepath.Dir(exe), "SuSearchData", "search.db")) {
		return "--startup"
	}
	return "--db " + windows.EscapeArg(db) + " --startup"
}

func startupLinkState(path, exe, db string) (bool, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var matches bool
	err := withShellLink(func(link *shellLink, file *persistFile) error {
		if err := linkCall(file.v.load, unsafe.Pointer(file), str(path), 0); err != nil {
			return err
		}
		var target, args [32768]uint16
		if err := linkCall(link.v.getPath, unsafe.Pointer(link), &target[0], uintptr(len(target)), 0, 4); err != nil {
			return err
		}
		if err := linkCall(link.v.getArguments, unsafe.Pointer(link), &args[0], uintptr(len(args))); err != nil {
			return err
		}
		matches = strings.EqualFold(windows.UTF16ToString(target[:]), exe) && strings.EqualFold(windows.UTF16ToString(args[:]), loginArgs(exe, db))
		return nil
	})
	return matches, err
}

func updateStartupLink(path, exe, db string, enabled bool) error {
	ours, err := startupLinkState(path, exe, db)
	if err != nil || ours == enabled {
		return err
	}
	if !enabled {
		return os.Remove(path)
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("已有其他位置的 SuSearch 启动快捷方式，请先在原程序中关闭")
	}
	err = withShellLink(func(link *shellLink, file *persistFile) error {
		for _, set := range []struct {
			fn    uintptr
			value string
		}{
			{link.v.setPath, exe}, {link.v.setArguments, loginArgs(exe, db)}, {link.v.setWorkingDirectory, filepath.Dir(exe)},
		} {
			if err := linkCall(set.fn, unsafe.Pointer(link), str(set.value)); err != nil {
				return err
			}
		}
		return linkCall(file.v.save, unsafe.Pointer(file), str(path), 1)
	})
	if err != nil {
		return err
	}
	ok, err := startupLinkState(path, exe, db)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("启动快捷方式校验失败")
	}
	return nil
}

// IShellLinkW and IPersistFile preserve the target and arguments as
// separate UTF-16 values. Never parse a command line to resolve a shortcut.
type shellLink struct {
	v *struct {
		win.IUnknownVtbl
		getPath                                         uintptr
		other                                           [5]uintptr
		setWorkingDirectory, getArguments, setArguments uintptr
		unused                                          [8]uintptr
		setPath                                         uintptr
	}
}
type persistFile struct {
	v *struct {
		win.IUnknownVtbl
		getClassID, isDirty, load, save uintptr
	}
}

func linkHRESULT(hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	if uint32(hr) == 0x80030005 { // STG_E_ACCESSDENIED
		return windows.ERROR_ACCESS_DENIED
	}
	if uint32(hr)>>16 == 0x8007 {
		return syscall.Errno(hr & 0xffff)
	}
	return fmt.Errorf("Windows 快捷方式错误 0x%08X", uint32(hr))
}
func linkCall(fn uintptr, self unsafe.Pointer, s *uint16, params ...uintptr) error {
	// The arguments are pointers into Go memory. Pin them for the native call.
	var pin runtime.Pinner
	pin.Pin(s)
	defer pin.Unpin()
	args := append([]uintptr{uintptr(self), uintptr(unsafe.Pointer(s))}, params...)
	hr, _, _ := syscall.SyscallN(fn, args...)
	return linkHRESULT(hr)
}
func withShellLink(use func(*shellLink, *persistFile) error) error {
	base := [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}
	clsid := win.CLSID{Data1: 0x00021401, Data4: base}
	iid := win.IID{Data1: 0x000214f9, Data4: base}
	persist := win.IID{Data1: 0x0000010b, Data4: base}
	var raw unsafe.Pointer
	var file *persistFile
	// COM may dispatch window messages before writing the interface
	// pointers. A nested Go callback can move this goroutine's stack.
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&clsid)
	pin.Pin(&iid)
	pin.Pin(&persist)
	pin.Pin(&raw)
	pin.Pin(&file)
	if hr := win.CoCreateInstance(&clsid, nil, win.CLSCTX_INPROC_SERVER, &iid, &raw); hr < 0 {
		return linkHRESULT(uintptr(hr))
	}
	link := (*shellLink)(raw)
	defer syscall.SyscallN(link.v.Release, uintptr(raw))
	hr, _, _ := syscall.SyscallN(link.v.QueryInterface, uintptr(raw), uintptr(unsafe.Pointer(&persist)), uintptr(unsafe.Pointer(&file)))
	if err := linkHRESULT(hr); err != nil {
		return err
	}
	defer syscall.SyscallN(file.v.Release, uintptr(unsafe.Pointer(file)))
	return use(link, file)
}
