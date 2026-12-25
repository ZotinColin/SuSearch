package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	startupPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupName   = "SuSearch"
	panelHotkeyID = 0x5353
)

// Check the exact command, including the executable path, before touching
// a value that might belong to a different portable copy.
func startupState(k registry.Key) (command string, exists, ours bool, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", false, false, err
	}
	command = `"` + exe + `" --startup`
	value, kind, err := k.GetStringValue(startupName)
	if errors.Is(err, registry.ErrNotExist) {
		return command, false, false, nil
	}
	return command, true, kind == registry.SZ && strings.EqualFold(value, command), err
}

func startupEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, startupPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	_, _, ours, err := startupState(k)
	return ours, err
}

func setStartup(enabled bool) error {
	const access = registry.QUERY_VALUE | registry.SET_VALUE
	k, err := registry.OpenKey(registry.CURRENT_USER, startupPath, access)
	if errors.Is(err, registry.ErrNotExist) {
		if !enabled {
			return nil
		}
		k, _, err = registry.CreateKey(registry.CURRENT_USER, startupPath, access)
	}
	if err != nil {
		return err
	}
	defer k.Close()
	command, exists, ours, err := startupState(k)
	if err != nil || enabled == ours {
		return err
	}
	if !enabled {
		return k.DeleteValue(startupName)
	}
	if exists {
		return errors.New("已有其他位置的 SuSearch 启动项，请先在原程序中关闭")
	}
	return k.SetStringValue(startupName, command)
}

var (
	registerHotkey   = windows.NewLazySystemDLL("user32.dll").NewProc("RegisterHotKey")
	unregisterHotkey = windows.NewLazySystemDLL("user32.dll").NewProc("UnregisterHotKey")
)

func changeHotkey(hwnd win.HWND, oldKey, newKey string) error {
	return replaceHotkey(oldKey, newKey, func(key string) error {
		const alt, ctrl, shift, noRepeat = 1, 2, 4, 0x4000
		var modifiers, vk uintptr
		switch key {
		case "Ctrl+Alt+S":
			modifiers, vk = ctrl|alt, 'S'
		case "Ctrl+Shift+Space":
			modifiers, vk = ctrl|shift, win.VK_SPACE
		case "Alt+Space":
			modifiers, vk = alt, win.VK_SPACE
		case "Ctrl+Alt+F":
			modifiers, vk = ctrl|alt, 'F'
		default:
			return errors.New("不支持此快捷键")
		}
		ok, _, err := registerHotkey.Call(uintptr(hwnd), panelHotkeyID, modifiers|noRepeat, vk)
		if ok != 0 {
			return nil
		}
		if errors.Is(err, windows.ERROR_HOTKEY_ALREADY_REGISTERED) {
			return fmt.Errorf("%s 已被占用，请选择其他快捷键", key)
		}
		return fmt.Errorf("无法注册 %s：%w", key, err)
	}, func() error {
		ok, _, err := unregisterHotkey.Call(uintptr(hwnd), panelHotkeyID)
		if ok == 0 {
			return fmt.Errorf("无法停用 %s：%w", oldKey, err)
		}
		return nil
	})
}
