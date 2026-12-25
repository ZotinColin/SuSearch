package desktop

import (
	"fmt"
	"strings"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/filetype"
)

// Edits stay local until Apply; a group of changes schedules only one scan.
type typePicker struct {
	draft    filetype.Selection
	category int
	focus    int // -1 category list, 0 group, 1..n extensions, then reset and apply
}

func (a *window) typeAction(key string, i int) {
	group := filetype.Groups[a.category]
	mask := filetype.Select(group.Exts)
	switch key {
	case "category":
		if i >= 0 && i < len(filetype.Groups) {
			a.category, a.focus = i, -1
		}
	case "extension":
		if i >= 0 && i < len(group.Exts) {
			a.draft ^= filetype.Select(group.Exts[i : i+1])
			a.focus = i + 1
		}
	case "groupcheck":
		if a.draft&mask == mask {
			a.draft &^= mask
		} else {
			a.draft |= mask
		}
		a.focus = 0
	case "resettypes":
		a.draft = filetype.Default()
		a.focus = len(group.Exts) + 1
	case "applytypes":
		p := a.prefs
		p.IndexTypes = a.draft
		changed := p.IndexTypes != a.prefs.IndexTypes
		a.applyPreferences(p)
		if a.prefs.IndexTypes == p.IndexTypes {
			a.back()
			if changed {
				a.flash("已保存文件类型，正在更新索引")
			}
		}
	}
}

func (a *window) typeBox() (box rect, rail, cols int) {
	w := min(930, a.width-32)
	top := clamp(116+(a.height-520)/12, 103, 146)
	h := min(540, a.height-top-bottom-14)
	rail = clamp(w/4, 138, 196)
	cols = clamp((w-rail-26)/120, 2, 4)
	if h < 330 {
		cols = max(cols, 3)
	}
	return rect{(a.width - w) / 2, top, w, h}, rail, cols
}

func (a *window) typeKey(k int, ctrl bool) bool {
	n := len(filetype.Groups[a.category].Exts)
	_, _, cols := a.typeBox()
	switch {
	case k == win.VK_TAB:
		step := 1
		if win.GetKeyState(win.VK_SHIFT) < 0 {
			step = -1
		}
		a.focus = (a.focus+1+step+n+4)%(n+4) - 1
	case ctrl && k == win.VK_RETURN:
		a.typeAction("applytypes", 0)
	case k == win.VK_RETURN || k == win.VK_SPACE:
		switch a.focus {
		case -1:
			a.focus = 0
		case 0:
			a.typeAction("groupcheck", 0)
		case n + 1:
			a.typeAction("resettypes", 0)
		case n + 2:
			a.typeAction("applytypes", 0)
		default:
			a.typeAction("extension", a.focus-1)
		}
	case k == win.VK_LEFT:
		if a.focus <= 0 || (a.focus-1)%cols == 0 {
			a.focus = -1
		} else {
			a.focus--
		}
	case k == win.VK_RIGHT:
		a.focus = min(a.focus+1, n+2)
	case k == win.VK_UP || k == win.VK_DOWN:
		step := 1
		if k == win.VK_UP {
			step = -1
		}
		if a.focus < 0 {
			a.category = (a.category + step + len(filetype.Groups)) % len(filetype.Groups)
		} else if a.focus == 0 && step > 0 {
			a.focus = 1
		} else {
			a.focus = clamp(a.focus+step*cols, 0, n+2)
		}
	default:
		return false
	}
	a.redraw()
	return true
}

func (a *window) typeCheck(id string, r rect, label string, on, mixed, focus bool) {
	a.add(id, r)
	bg := white
	if a.hot == id {
		bg = hover
	}
	if focus {
		a.outline(r, 5, bg, blue)
	} else if bg != white {
		a.fill(r, 5, bg)
	}
	c := rect{r.x + 8, r.y + (r.h-16)/2, 16, 16}
	if on || mixed {
		a.fill(c, 4, blue)
		if mixed {
			a.fill(rect{c.x + 3, c.y + 7, 10, 2}, 0, white)
		} else {
			for i := 0; i < 9; i++ {
				y := 7 + i
				if i > 3 {
					y = 13 - i
				}
				a.fill(rect{c.x + 3 + i, c.y + y, 2, 2}, 0, white)
			}
		}
	} else {
		a.outline(c, 4, white, 0x94a4be)
	}
	a.left(rect{c.x + 24, r.y, r.w - 34, r.h}, label, 14, ink)
}

func (a *window) drawFileTypes() {
	box, rail, cols := a.typeBox()
	x, y, end := box.x, box.y, box.x+box.w
	a.button("back", rect{x, y - 44, 34, 34}, "prev", "", outline)
	a.left(rect{x + 46, y - 44, 128, 34}, "索引文件类型", -17, ink)
	a.button("resettypes", rect{end - 190, y - 44, 98, 34}, "", "恢复默认", outline)
	a.button("applytypes", rect{end - 82, y - 44, 82, 34}, "", "应用", primary)
	if box.w > 530 {
		a.right(rect{x + 185, y - 44, box.w - 390, 34}, fmt.Sprintf("已选 %d 种", a.draft.Count()), 14, muted)
	}
	a.outline(box, 9, white, border)
	a.fill(rect{x + rail, y + 1, 1, box.h - 2}, 0, line)
	group := filetype.Groups[a.category]
	n := len(group.Exts)
	if a.focus > n {
		left, w := end-190, 98
		if a.focus == n+2 {
			left, w = end-82, 82
		}
		a.fill(rect{left + 8, y - 7, w - 16, 2}, 1, blue)
	}
	// Compact heights shrink the category rows, not the text.
	row := min(43, (box.h-12)/len(filetype.Groups))
	for i, g := range filetype.Groups {
		r := rect{x + 6, y + 6 + i*row, rail - 12, row - 1}
		id := fmt.Sprintf("category:%d", i)
		a.add(id, r)
		fg, size := text, 14
		if i == a.category {
			if a.focus < 0 {
				a.outline(r, 5, tint, blue)
			} else {
				a.fill(r, 5, tint)
			}
			fg, size = blue, -14
		} else if a.hot == id {
			a.fill(r, 5, hover)
		}
		mask := filetype.Select(g.Exts)
		count := (a.draft & mask).Count()
		a.left(rect{r.x + 10, r.y, r.w - 55, r.h}, g.Name, size, fg)
		a.right(rect{r.x + r.w - 44, r.y, 34, r.h}, fmt.Sprintf("%d/%d", count, len(g.Exts)), 12, fg)
	}
	left := x + rail + 12
	w := end - left - 12
	header := clamp(box.h/6, 34, 58)
	mask := filetype.Select(group.Exts)
	picked := a.draft & mask
	a.typeCheck("groupcheck", rect{left, y + 5, w, header - 6}, "全选本组", picked == mask, picked != 0 && picked != mask, a.focus == 0)
	if w >= 285 {
		a.right(rect{left + 110, y + 5, w - 120, header - 6}, group.Name, 14, muted)
	}
	a.fill(rect{left + 5, y + header, w - 10, 1}, 0, line)
	footer := 40
	if box.h < 300 {
		footer = 0
	}
	cellW := w / cols
	cellH := min(46, (box.h-header-footer-12)/((n+cols-1)/cols))
	for i, ext := range group.Exts {
		r := rect{left + i%cols*cellW, y + header + 6 + i/cols*cellH, cellW - 2, cellH - 2}
		a.typeCheck(fmt.Sprintf("extension:%d", i), r, strings.ToUpper(ext), a.draft.Enabled(ext), false, a.focus == i+1)
	}
	if footer > 0 {
		note := "取消勾选后移除对应索引，原文件保留"
		if filetype.Technical(group.Exts[0]) {
			note = "每份最多 16 MiB、10 万条记录 · 用记事本打开"
		}
		if group.Exts[0] == "eml" {
			note = "检索主题、收发件人和正文，跳过附件"
		}
		if group.Exts[0] == "wps" {
			note = "支持采用 Office 兼容格式的 WPS 文件"
		}
		if group.Exts[0] == "pdf" {
			note = "只提取文字层，跳过扫描图像"
		}
		a.fill(rect{left + 5, y + box.h - footer, w - 10, 1}, 0, line)
		a.left(rect{left + 8, y + box.h - footer, w - 14, footer}, note, 13, muted)
	}
}
