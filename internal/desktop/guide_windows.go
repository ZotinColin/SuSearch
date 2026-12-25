package desktop

import (
	"fmt"
	"strings"
)

var examples = []struct{ title, query, detail string }{
	{"任一关键词", "合同A 公司A", "任一词命中即可，两个都命中的排在前面"},
	{"同时匹配", "广州 AND 2026", "同一文件名、行、段或页中同时出现两个词"},
	{"完整短语", "“采购 合同” 验收", "包含完整短语「采购 合同」或「验收」"},
	{"文件类型", "ext:xlsx,csv 18472", "只在 Excel 表格和 CSV 中查找编号"},
	{"文件名与正文", "name:采购 content:签收", "文件名含「采购」，正文含「签收」"},
	{"所在路径", "path:“项目 2026” 合同", "在路径含「项目 2026」的文件里查找「合同」"},
}

var shortcuts = []struct{ group, label, keys string }{
	{"搜索", "聚焦搜索框", "Ctrl+K"},
	{"搜索", "上一条 / 下一条", "↑|↓"},
	{"搜索", "向上 / 向下翻屏", "Page Up|Page Down"},
	{"搜索", "切换预览", "F4"},
	{"文件", "打开原件", "Enter"},
	{"文件", "在文件夹中定位", "Ctrl+Enter"},
	{"窗口", "切换帮助标签", "Tab"},
	{"窗口", "查询语法", "F1"},
	{"窗口", "核对索引", "F5"},
	{"窗口", "打开设置", "Ctrl+,"},
	{"窗口", "运行诊断", "F12"},
	{"窗口", "返回或清空搜索", "Esc"},
}

func (a *window) guideCount() int {
	if a.page == "help" {
		return len(examples)
	}
	return len(shortcuts)
}

func (a *window) guideLayout() (box rect, row, visible int) {
	w := min(932, a.width-32)
	y := 116
	if a.height < 450 {
		y = 104
	}
	room := a.height - bottom - y - 14
	count := a.guideCount()
	minRow, maxRow := 36, 48
	if a.page == "help" {
		minRow, maxRow = 46, 68
		if w < 720 {
			minRow, maxRow = 62, 76
		}
	}
	if room < count*minRow {
		room -= 38
	}
	row = clamp((room-2)/count, minRow, maxRow)
	visible = clamp((room-2)/row, 1, count)
	return rect{(a.width - w) / 2, y, w, row*visible + 2}, row, visible
}

func (a *window) drawGuide() {
	box, rh, n := a.guideLayout()
	x, y, w := box.x, box.y, box.w
	end := x + w
	a.button("back", rect{x, y - 44, 34, 34}, "prev", "", outline)
	for i, label := range []string{"查询语法", "快捷键"} {
		page := []string{"help", "shortcuts"}[i]
		tab := rect{x + 48 + 90*i, y - 44, 88, 34}
		a.add(page, tab)
		fg := text
		if a.page == page {
			fg = blue
			a.fill(rect{tab.x + 14, tab.y + 32, tab.w - 28, 3}, 1, blue)
		} else if a.hot == page {
			a.fill(tab, 6, tint)
		}
		a.center(tab, label, -15, fg)
	}
	if a.page == "help" && w >= 430 {
		a.right(rect{end - 180, y - 44, 178, 34}, "点击示例试搜", 13, text)
	}
	a.outline(box, 8, white, border)
	total := a.guideCount()
	for j := 0; j < n && a.pageOffset+j < total; j++ {
		i := a.pageOffset + j
		ry := y + 1 + j*rh
		if j > 0 {
			a.fill(rect{x + 16, ry, w - 32, 1}, 0, line)
		}
		if a.page == "help" {
			item := examples[i]
			id := fmt.Sprintf("sample:%d", i)
			row := rect{x + 4, ry + 2, w - 8, rh - 4}
			a.add(id, row)
			if id == a.hot {
				a.fill(row, 5, hover)
			}
			lineH, top := rh, ry
			if w < 720 {
				lineH, top = 30, ry+(rh-52)/2
			}
			a.left(rect{x + 18, top, 107, lineH}, item.title, -14, ink)
			sample := rect{x + 134, top + (lineH-28)/2, min(w-160, a.widthOf(item.query, 14)+20), 28}
			a.fill(sample, 5, tint)
			a.center(sample, item.query, 14, blue)
			if w < 720 {
				a.left(rect{x + 18, top + 31, w - 38, 22}, item.detail, 13, text)
			} else {
				a.left(rect{x + 368, ry, w - 400, rh}, item.detail, 14, text)
			}
			if id == a.hot {
				a.icon("next", end-24, ry+rh/2-8, 16, blue)
			}
		} else {
			item := shortcuts[i]
			if j == 0 || item.group != shortcuts[i-1].group {
				a.left(rect{x + 18, ry, 58, rh}, item.group, -14, blue)
			}
			a.left(rect{x + 94, ry, w - 280, rh}, item.label, 14, ink)
			a.drawKeys(item.keys, end-20, ry+rh/2)
		}
	}
	if n < total {
		y := box.y + box.h + 6
		a.right(rect{end - 218, y, 134, 30}, fmt.Sprintf("%d – %d / %d", a.pageOffset+1, a.pageOffset+n, total), 13, text)
		a.button("up", rect{end - 68, y, 30, 30}, "prev", "", outline)
		a.button("down", rect{end - 32, y, 30, 30}, "next", "", outline)
	}
}

func (a *window) drawKeys(keys string, right, cy int) {
	// Render combinations as individual keycaps, and alternative keys in pairs.
	parts := strings.FieldsFunc(keys, func(r rune) bool { return r == '+' || r == '|' })
	for i := len(parts) - 1; i >= 0; i-- {
		w := max(27, a.widthOf(parts[i], 13)+16)
		right -= w
		b := rect{right, cy - 13, w, 26}
		a.outline(b, 5, panel, color(0xcbd5e5))
		a.center(b, parts[i], 13, ink)
		if i != 0 && strings.Contains(keys, "+") {
			right -= 20
			a.center(rect{right, cy - 13, 20, 26}, "+", 13, text)
		} else {
			right -= 6
		}
	}
}
