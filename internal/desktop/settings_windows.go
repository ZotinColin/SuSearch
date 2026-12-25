package desktop

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/winshell"
)

const settingsRows = 7

func (a *window) loadSettings() error {
	p, err := loadPreferences(filepath.Dir(a.service.Path()))
	a.prefs = p
	a.setTextMode(p.TextMode)
	if err != nil {
		return err
	}
	if err = changeHotkey(a.hwnd, "", p.Hotkey); err != nil {
		a.prefs.Hotkey = ""
	}
	if p.MCPEnabled {
		return errors.Join(err, a.startMCP(p))
	}
	return err
}

func (a *window) settingsError(err error) {
	win.MessageBox(a.hwnd, str(err.Error()), str("SuSearch 设置"), win.MB_ICONWARNING)
}

func (a *window) exitApp() { win.DestroyWindow(a.hwnd) }

func (a *window) showPanel(page string) {
	a.cancelHotkeyCapture()
	a.menu, a.page, a.pageOffset, a.prefFocus = "", page, 0, -1
	if win.IsIconic(a.hwnd) {
		win.ShowWindow(a.hwnd, win.SW_RESTORE)
	} else if !win.IsWindowVisible(a.hwnd) {
		win.ShowWindow(a.hwnd, win.SW_SHOW)
	}
	win.SetForegroundWindow(a.hwnd)
	if page == "preferences" {
		win.SetFocus(a.hwnd)
		enabled, err := winshell.StartupEnabled(a.service.Path())
		a.autoStart = enabled
		if err != nil {
			a.settingsError(err)
		}
	} else {
		win.SetFocus(a.edit)
		win.SendMessage(a.edit, win.EM_SETSEL, 0, ^uintptr(0))
	}
	a.redraw()
}

func (a *window) back() {
	a.cancelHotkeyCapture()
	switch {
	case a.page == "filetypes" || a.page == "mcp":
		a.page = "preferences"
	case a.page == "raw":
		a.page = "diagnose"
	case a.page == "diagnose" && a.diagnosticParent == "preferences":
		a.page = "preferences"
	default:
		a.page = ""
		win.SetFocus(a.edit)
	}
	a.pageOffset = 0
	a.redraw()
}

func (a *window) settingsKey(k int) bool {
	switch k {
	case win.VK_TAB, win.VK_UP, win.VK_DOWN:
		step := 1
		if k == win.VK_UP || (k == win.VK_TAB && win.GetKeyState(win.VK_SHIFT) < 0) {
			step = -1
		}
		if a.prefFocus < 0 && step < 0 {
			a.prefFocus = 0
		}
		a.prefFocus = (a.prefFocus + step + settingsRows) % settingsRows
	case win.VK_RETURN, win.VK_SPACE:
		if a.prefFocus >= 0 {
			a.changeSetting(a.prefFocus)
		}
	case win.VK_LEFT, win.VK_RIGHT:
		if a.prefFocus == 2 && a.prefs.CloseToTray != (k == win.VK_RIGHT) {
			a.changeSetting(2)
		} else if a.prefFocus == 3 {
			step := 1
			if k == win.VK_LEFT {
				step = -1
			}
			a.chooseTextMode(slices.Index(textModes, a.prefs.TextMode) + step)
		}
	default:
		return false
	}
	a.redraw()
	return true
}

func (a *window) chooseTextMode(index int) {
	a.prefFocus = 3
	p := a.prefs
	p.TextMode = textModes[(index+len(textModes))%len(textModes)]
	a.applyPreferences(p)
}

func (a *window) changeSetting(row int) {
	a.cancelHotkeyCapture()
	a.prefFocus = row
	p := a.prefs
	switch row {
	case 0:
		if err := winshell.SetStartup(a.service.Path(), !a.autoStart); err != nil {
			a.settingsError(err)
			return
		}
		a.autoStart = !a.autoStart
		return
	case 1:
		win.SetFocus(a.hwnd)
		a.updateHotkeyCapture()
		return
	case 2:
		p.CloseToTray = !p.CloseToTray
	case 3:
		a.chooseTextMode(slices.Index(textModes, p.TextMode) + 1)
		return
	case 4:
		a.typePicker = typePicker{draft: p.IndexTypes, focus: -1}
		a.page = "filetypes"
		a.pageOffset = 0
		return
	case 5:
		a.page, a.mcpFocus = "mcp", -1
		return
	case 6:
		a.click("diagnose")
		return
	default:
		return
	}
	a.applyPreferences(p)
}

func (a *window) applyPreferences(p preferences) {
	if p == a.prefs {
		return
	}
	if err := changeHotkey(a.hwnd, a.prefs.Hotkey, p.Hotkey); err != nil {
		if errors.Is(err, errHotkeyLost) {
			a.prefs.Hotkey = ""
		}
		a.settingsError(err)
		return
	}
	if err := savePreferences(filepath.Dir(a.service.Path()), p); err != nil {
		if restoreErr := changeHotkey(a.hwnd, p.Hotkey, a.prefs.Hotkey); restoreErr != nil {
			a.prefs.Hotkey = p.Hotkey
			if errors.Is(restoreErr, errHotkeyLost) {
				a.prefs.Hotkey = ""
			}
			a.settingsError(fmt.Errorf("无法保存设置，%w。恢复快捷键失败，%v", err, restoreErr))
			return
		}
		a.settingsError(fmt.Errorf("无法保存设置，%w", err))
		return
	}
	if p.IndexTypes != a.prefs.IndexTypes {
		a.service.SetTypes(p.IndexTypes)
	}
	a.prefs = p
	a.setTextMode(p.TextMode)
}

func heldModifiers() int {
	var mods int
	if win.GetKeyState(win.VK_CONTROL) < 0 {
		mods |= modCtrl
	}
	if win.GetKeyState(win.VK_MENU) < 0 {
		mods |= modAlt
	}
	if win.GetKeyState(win.VK_SHIFT) < 0 {
		mods |= modShift
	}
	if win.GetKeyState(win.VK_LWIN) < 0 || win.GetKeyState(win.VK_RWIN) < 0 {
		mods |= modWin
	}
	return mods
}

func (a *window) updateHotkeyCapture() {
	a.hotkeyCapture = "按下快捷键"
	if mods := heldModifiers(); mods != 0 {
		a.hotkeyCapture = hotkey{mods: mods}.String() + "…"
	}
	a.redraw()
}

func (a *window) cancelHotkeyCapture() {
	if a.hotkeyCapture != "" {
		a.hotkeyCapture = ""
		a.redraw()
	}
}

func (a *window) captureHotkey(vk int) bool {
	if a.hotkeyCapture == "" {
		return false
	}
	k := hotkey{mods: heldModifiers(), vk: vk}
	switch vk {
	case win.VK_ESCAPE:
		a.cancelHotkeyCapture()
		return true
	case win.VK_CONTROL, win.VK_MENU, win.VK_SHIFT, win.VK_LWIN, win.VK_RWIN:
		a.updateHotkeyCapture()
		return true
	case win.VK_F4:
		if k.mods&modAlt != 0 {
			a.cancelHotkeyCapture()
			return false
		}
	}
	p := a.prefs
	if (vk == win.VK_DELETE || vk == win.VK_BACK) && k.mods == 0 {
		p.Hotkey = ""
	} else if err := k.validate(); err != nil {
		a.flash(err.Error())
		return true
	} else {
		p.Hotkey = k.String()
	}
	a.cancelHotkeyCapture()
	a.applyPreferences(p)
	return true
}

// The control rail is always right-aligned, even when the captions collapse.
func (a *window) settingsBox() (rect, int) {
	w := min(760, a.width-32)
	y := clamp(116+(a.height-500)/10, 103, 150)
	h := clamp((a.height-y-bottom-14)/settingsRows, 36, 78)
	return rect{(a.width - w) / 2, y, w, h*settingsRows + 2}, h
}

func (a *window) drawPreferences() {
	box, h := a.settingsBox()
	x, y, w := box.x, box.y, box.w
	right := x + w - 20
	a.button("back", rect{x, y - 44, 34, 34}, "prev", "", outline)
	a.left(rect{x + 48, y - 44, 124, 34}, "设置", -18, ink)
	end := right + 18
	if a.prefs.CloseToTray {
		a.button("quit", rect{end - 82, y - 44, 82, 34}, "", "退出程序", outline)
		end -= 100
	}
	a.right(rect{x + 116, y - 44, end - x - 116, 34}, appName+"   "+version, 13, muted)
	a.outline(box, 9, white, border)
	labels := [settingsRows]string{"开机自启动", "唤出搜索", "关闭窗口时", "文字显示", "索引文件类型", "Agent / MCP", "运行诊断"}
	sub := [settingsRows]string{"登录 Windows 后在后台运行", "全局快捷键", "隐藏到托盘后继续更新索引", "跟随 Windows 字体平滑设置", "按类别选择要检索的格式", "本机 Agent 只读访问索引", "内存、索引占用和未索引类型"}
	if !a.trayActive {
		sub[2] = "托盘暂不可用，隐藏后可双击程序唤回"
	}
	if a.lowIL {
		sub[0] = "当前进程完整性低，启动项可能受限"
	}
	switch a.textMode {
	case "cleartype":
		sub[3] = "使用 ClearType 字体平滑"
	case "sharp":
		sub[3] = "关闭字体平滑"
	}
	key, fg, bg, edge := a.prefs.Hotkey, ink, white, border
	if key == "" {
		key, fg = "未启用", muted
	}
	if a.hotkeyCapture != "" {
		key, fg, bg, edge = a.hotkeyCapture, blue, tint, blue
		sub[1] = "Esc 取消   ·   Delete 清除"
	}
	const rail = 216
	keyWidth := min(max(rail, a.widthOf(key, 14)+24), w-120)
	for i, title := range labels {
		ry := y + 1 + i*h
		cy := ry + h/2
		id := fmt.Sprintf("setting:%d", i)
		r := rect{x + 4, ry + 2, w - 8, h - 4}
		if i > 0 {
			a.fill(rect{x + 20, ry, w - 40, 1}, 0, line)
		}
		if i == a.prefFocus {
			a.outline(r, 6, white, blue)
		} else if a.hot == id {
			a.fill(r, 6, hover)
		}
		a.add(id, r)
		caption := w - rail - 52
		if i == 1 {
			caption = w - keyWidth - 52
		}
		if h >= 60 && w >= 490 {
			a.left(rect{x + 20, cy - 23, caption, 24}, title, -15, ink)
			a.left(rect{x + 20, cy + 2, caption, 21}, sub[i], 13, text)
		} else {
			a.left(rect{x + 16, ry, caption + 12, h}, title, -14, ink)
			if i == 1 && a.hotkeyCapture != "" && caption >= 80+a.widthOf(sub[1], 13) {
				a.left(rect{x + 92, ry, caption - 72, h}, sub[1], 13, text)
			}
		}
		switch i {
		case 0:
			a.drawToggle(right, cy, a.autoStart)
		case 1:
			field := rect{right - keyWidth, cy - 16, keyWidth, 32}
			a.outline(field, 6, bg, edge)
			a.center(field.inset(2), key, 14, fg)
		case 2, 3:
			choices := []string{"退出程序", "隐藏到托盘"}
			selected := 0
			if a.prefs.CloseToTray {
				selected = 1
			}
			if i == 3 {
				choices = []string{"系统", "ClearType", "锐利"}
				selected = slices.Index(textModes, a.prefs.TextMode)
			}
			a.fill(rect{right - rail, cy - 16, rail, 32}, 7, color(0xeef1f7))
			left := right - rail + 3
			for j, label := range choices {
				bw := (rail - 6) / 2
				if i == 3 {
					// Leave equal padding around the longer ClearType label.
					bw = [...]int{60, rail - 126, 60}[j]
				}
				b := rect{left, cy - 13, bw, 26}
				left += bw
				fg := text
				if j == selected {
					a.fill(b, 5, white)
					fg = blue
					a.add("chosen", b)
				} else if i == 3 {
					a.add(fmt.Sprintf("font:%d", j), b)
				}
				a.center(b, label, 14, fg)
			}
		case 4, 5, 6:
			value := "F12"
			if i == 4 {
				value = fmt.Sprintf("已选 %d 种", a.prefs.IndexTypes.Count())
			} else if i == 5 {
				value = a.mcpStatus()
			}
			a.right(rect{right - 170, ry, 144, h}, value, 13, text)
			a.icon("next", right-16, cy-8, 16, text)
		}
	}
}

func (a *window) drawToggle(right, cy int, on bool) {
	bg, dx, label := color(0x8191aa), 0, "关"
	if on {
		bg, dx, label = blue, 18, "开"
	}
	a.right(rect{right - 100, cy - 12, 50, 24}, label, 13, text)
	a.fill(rect{right - 40, cy - 11, 40, 22}, 11, bg)
	a.fill(rect{right - 37 + dx, cy - 8, 16, 16}, 8, white)
}

// Paired horizontal sliders remain legible at 16 logical pixels.
func (a *window) settingsButton(r rect) {
	a.add("preferences", r)
	fg := text
	if a.page == "preferences" || a.page == "filetypes" || a.page == "mcp" || a.hot == "preferences" {
		fg = blue
		a.fill(r, 6, tint)
	}
	x, y := r.x+(r.w-16)/2, r.y+r.h/2
	if r.w > 48 {
		x = r.x + 10
		a.left(rect{x + 23, r.y, r.w - 34, r.h}, "设置", 13, fg)
	}
	for i, dy := range []int{-4, 4} {
		a.fill(rect{x, y + dy - 1, 16, 2}, 1, fg)
		a.fill(rect{x + 3 + 7*i, y + dy - 4, 3, 8}, 1, fg)
	}
}
