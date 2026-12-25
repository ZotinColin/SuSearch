package desktop

import (
	"errors"
	"strconv"
	"strings"
)

// RegisterHotKey modifier bits and virtual key codes. Settings and the
// recorder use the same mapping so every saved shortcut can be reloaded.
const (
	modAlt = 1 << iota
	modCtrl
	modShift
	modWin
)

var hotkeyModifiers = []struct {
	bit  int
	name string
}{{modCtrl, "Ctrl"}, {modAlt, "Alt"}, {modShift, "Shift"}, {modWin, "Win"}}

var hotkeyNames = func() map[int]string {
	names := map[int]string{
		0x20: "Space", 0x21: "PageUp", 0x22: "PageDown", 0x23: "End", 0x24: "Home",
		0x25: "Left", 0x26: "Up", 0x27: "Right", 0x28: "Down", 0x2D: "Insert",
		0x6A: "NumMul", 0x6B: "NumAdd", 0x6D: "NumSub", 0x6E: "NumDot", 0x6F: "NumDiv",
		0xBA: ";", 0xBB: "=", 0xBC: ",", 0xBD: "-", 0xBE: ".", 0xBF: "/", 0xC0: "`",
		0xDB: "[", 0xDC: "\\", 0xDD: "]", 0xDE: "'",
	}
	for vk := 'A'; vk <= 'Z'; vk++ {
		names[int(vk)] = string(vk)
	}
	for i := range 10 {
		names['0'+i] = strconv.Itoa(i)
		names[0x60+i] = "Num" + strconv.Itoa(i)
	}
	for i := range 24 {
		names[0x70+i] = "F" + strconv.Itoa(i+1)
	}
	return names
}()

type hotkey struct{ mods, vk int }

func (k hotkey) String() string {
	var s string
	for _, m := range hotkeyModifiers {
		if k.mods&m.bit != 0 {
			s += m.name + "+"
		}
	}
	return s + hotkeyNames[k.vk]
}

func (k hotkey) validate() error {
	switch {
	case hotkeyNames[k.vk] == "":
		return errors.New("不支持此按键，请换一个组合")
	case k.vk == 0x7B, k.vk == 0x73 && k.mods&modAlt != 0, k.vk == 'L' && k.mods == modWin:
		return errors.New("此快捷键已由系统保留")
	case k.vk == 0xBC && k.mods == modCtrl:
		return errors.New("Ctrl+, 用于打开设置")
	case k.mods&^modShift == 0 && (k.vk < 0x70 || k.vk > 0x87):
		return errors.New("请同时按住 Ctrl、Alt 或 Win")
	}
	return nil
}

func parseHotkey(s string) (hotkey, error) {
	if s == "" {
		return hotkey{}, nil
	}
	var k hotkey
	parts := strings.Split(s, "+")
	for _, part := range parts[:len(parts)-1] {
		var bit int
		for _, m := range hotkeyModifiers {
			if strings.EqualFold(strings.TrimSpace(part), m.name) {
				bit = m.bit
				break
			}
		}
		if bit == 0 || k.mods&bit != 0 {
			return hotkey{}, errors.New("快捷键组合无效，请重新设置")
		}
		k.mods |= bit
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	for vk, name := range hotkeyNames {
		if strings.EqualFold(name, last) {
			k.vk = vk
			break
		}
	}
	if err := k.validate(); err != nil {
		return hotkey{}, err
	}
	return k, nil
}
