package desktop

import (
	"errors"
	"fmt"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const panelHotkeyID = 0x5353

var (
	registerHotkey   = windows.NewLazySystemDLL("user32.dll").NewProc("RegisterHotKey")
	unregisterHotkey = windows.NewLazySystemDLL("user32.dll").NewProc("UnregisterHotKey")
)

func changeHotkey(hwnd win.HWND, oldKey, newKey string) error {
	return replaceHotkey(oldKey, newKey, func(key string) error {
		const noRepeat = 0x4000
		k, err := parseHotkey(key)
		if err != nil {
			return err
		}
		ok, _, err := registerHotkey.Call(uintptr(hwnd), panelHotkeyID, uintptr(k.mods|noRepeat), uintptr(k.vk))
		if ok != 0 {
			return nil
		}
		if errors.Is(err, windows.ERROR_HOTKEY_ALREADY_REGISTERED) {
			return fmt.Errorf("%s 已被占用，请换一个快捷键", key)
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
