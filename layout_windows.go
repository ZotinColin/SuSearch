package main

import (
	"fmt"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
	"path/filepath"
	"strings"
	"time"
)

var types = []struct{ title, ext string }{
	{"全部文档", ""}, {"Word 文档", "doc,docx"}, {"Excel 表格", "xls,xlsx,xlsm"}, {"演示文稿", "ppt,pptx"}, {"PDF 文档", "pdf"}, {"文本文件", "txt,md"}, {"CSV / TSV", "csv,tsv"},
}
var tips = [][2]string{
	{"合同A 公司A", "空格分隔，匹配任意一项。全部命中的结果排在前面。"},
	{"“采购 合同” 验收", "匹配完整短语「采购 合同」或「验收」。"},
	{"广州 AND 2026", "两个词都出现在同一个文件名、段落、行或页面。"},
	{"ext:xlsx,csv 18472", "只查指定文件类型。"},
	{"name:采购 content:签收", "文件名包含「采购」，正文中包含「签收」。"},
	{"path:“项目 2026” 合同", "限定文件所在路径。"},
	{"Ctrl+K    ↑ ↓    Enter", "聚焦搜索框、选择结果、打开文件。Ctrl+Enter 打开所在目录。"},
	{"F4    F5    F12", "切换预览、刷新索引、查看诊断。Esc 返回或清空输入。"},
}

func fileIcon(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".doc", ".docx":
		return "word"
	case ".xls", ".xlsx", ".xlsm":
		return "sheet"
	case ".csv", ".tsv":
		return "csv"
	case ".ppt", ".pptx":
		return "slides"
	case ".pdf":
		return "pdf"
	}
	return "text"
}

const (
	bodyY  = 90
	bottom = 36
	rowH   = 60
)

func (a *window) split() int {
	if !a.preview {
		return a.width
	}
	return min(a.width*58/100, a.width-360)
}
func (a *window) visible() int { return max(1, (a.height-bodyY-bottom-6)/rowH) }
func (a *window) layout() {
	w, h := a.width, a.height
	a.fill(rect{0, 0, w, h}, 0, white)
	a.header()
	if a.page != "" {
		a.settings()
	} else {
		a.filters()
		switch {
		case a.err != nil:
			a.empty("查询出错", a.err.Error(), false)
		case len(a.state.roots) == 0 && a.state.revision > 0:
			a.empty("添加文档目录", "", true)
		case len(a.hits) == 0 && a.id == a.sequence:
			if a.state.scanning || a.state.pending > 0 {
				a.empty("正在建立索引", "", false)
			} else if a.state.total == 0 {
				a.empty("目录中没有可索引的文档", "", true)
			} else {
				a.empty("没有找到匹配的文档", "", false)
			}
		case len(a.hits) > 0:
			a.list()
			if a.preview {
				a.details()
			}
		}
	}
	a.statusbar()
	if a.menu != "" {
		a.popup()
	}
	a.fill(rect{0, 0, w, 1}, 0, border)
	a.fill(rect{0, h - 1, w, 1}, 0, border)
	a.fill(rect{0, 0, 1, h}, 0, border)
	a.fill(rect{w - 1, 0, 1, h}, 0, border)
}
func (a *window) header() {
	w := a.width
	r := a.inputBox()
	// Every control in the title row shares the search field's vertical bounds.
	item := func(x, width int) rect { return rect{x, r.y, width, r.h} }
	a.icon("brand", 16, r.y+2, 32, 0)
	a.left(rect{56, r.y, 107, 21}, appName, -16, ink)
	a.left(rect{57, r.y + 20, 106, 15}, "BY ZotinColin", 11, muted)
	edge := border
	if win.GetFocus() == a.edit {
		edge = blue
	}
	a.outline(r, 7, white, edge)
	a.add("input", r)
	a.icon("search", r.x+10, r.y+9, 18, blue)
	if a.query.Text != "" {
		a.button("clear", rect{r.x + r.w - 31, r.y + 4, 26, 28}, "close", "", plain)
	}
	a.button("roots", item(w-318, 104), "folder", "索引目录", outline)
	a.button("help", item(w-206, 76), "help", "语法", outline)
	a.fill(rect{w - 120, r.y + 9, 1, 18}, 0, border)
	a.button("min", item(w-112, 36), "minimize", "", plain)
	icon := "maximize"
	if win.IsZoomed(a.hwnd) {
		icon = "restore"
	}
	a.button("max", item(w-76, 36), icon, "", plain)
	a.button("close", item(w-40, 36), "close", "", plain)
}
func (a *window) filters() {
	w := a.width
	a.fill(rect{1, bodyY - 1, w - 2, 1}, 0, border)
	for i, key := range []string{"all", "name", "content"} {
		r := rect{12 + i*62, 54, 60, 30}
		id := "scope:" + key
		a.add(id, r)
		fg, size := text, 14
		if key == a.query.Scope {
			fg = blue
			size = -14
			a.fill(rect{r.x + 10, bodyY - 4, 40, 3}, 1, blue)
		} else if a.hot == id {
			a.fill(r, 6, hover)
		}
		a.center(r, []string{"全部", "文件名", "正文"}[i], size, fg)
	}
	a.fill(rect{203, 61, 1, 16}, 0, border)
	title := types[0].title
	for _, entry := range types {
		if entry.ext == a.query.Ext {
			title = entry.title
		}
	}
	r := rect{212, 54, 124, 30}
	a.add("formats", r)
	if a.hot == "formats" || a.menu == "formats" {
		a.fill(r, 6, hover)
	}
	a.icon("grid", 220, 61, 16, text)
	a.left(rect{243, 54, 72, 30}, title, 13, text)
	a.icon("down", 314, 62, 14, text)
	a.fill(rect{346, 54, 154, 30}, 7, hover)
	for i, label := range []string{"任一匹配", "同时匹配"} {
		id := fmt.Sprintf("match:%d", i)
		r := rect{349 + i*75, 57, 73, 24}
		a.add(id, r)
		if a.query.MatchAll == (i == 1) {
			a.fill(r, 5, white)
			a.center(r, label, -13, blue)
		} else {
			a.center(r, label, 13, text)
		}
	}
	style := plain
	if a.preview {
		style = selected
	}
	a.button("preview", rect{w - 92, 54, 76, 30}, "panel", "预览", style)
	count := fmt.Sprintf("%d 条结果", len(a.hits))
	if a.more || a.query.Offset > 0 {
		count = fmt.Sprintf("%d – %d", a.query.Offset+1, a.query.Offset+len(a.hits))
		if a.query.Offset > 0 {
			a.button("prev", rect{w - 158, 54, 26, 30}, "prev", "", plain)
		}
		if a.more {
			a.button("next", rect{w - 130, 54, 26, 30}, "next", "", plain)
		}
	}
	end := w - 106
	if a.more || a.query.Offset > 0 {
		end = w - 164
	}
	if a.id != a.sequence {
		count = "检索中…"
	} else if len(a.hits) > 0 {
		count += fmt.Sprintf("    ·    %.1f ms", a.duration)
	} else {
		count = ""
	}
	a.right(rect{506, 54, end - 506, 30}, count, 13, muted)
}
func (a *window) empty(title, sub string, add bool) {
	x, y := a.width/2, (a.height+bodyY-bottom)/2
	a.icon("empty", x-64, y-102, 96, 0)
	a.center(rect{30, y + 4, a.width - 60, 30}, title, -17, ink)
	if add {
		a.button("plus", rect{x - 66, y + 52, 132, 36}, "plus", "添加目录", primary)
	} else {
		a.center(rect{30, y + 42, a.width - 60, 26}, sub, 14, muted)
	}
}
func (a *window) list() {
	w := a.split()
	restore := a.clip(rect{1, bodyY, w - 1, a.height - bodyY - bottom})
	defer restore()
	for i := a.top; i < len(a.hits) && i <= a.top+a.visible(); i++ {
		h := a.hits[i]
		y := bodyY + 4 + (i-a.top)*rowH
		id := fmt.Sprintf("row:%d", i)
		r := rect{10, y, w - 18, rowH - 4}
		a.add(id, r)
		if a.selected == i {
			a.fill(r, 7, tint)
		} else if a.hot == id {
			a.fill(r, 7, panel)
		} else if i > a.top && i != a.selected+1 {
			a.fill(rect{60, y - 2, w - 79, 1}, 0, line)
		}
		a.icon(fileIcon(h.Path), 20, y+14, 28, 0)
		loc := h.Location
		if loc == "文件名" && h.State != "ready" {
			loc = stateName(h.State)
		}
		locWidth := min(w/3, a.widthOf(loc, 12)+4)
		title := filepath.Base(h.Path)
		a.mark(rect{60, y + 4, w - 92 - locWidth, 24}, title, -15, ink, a.words)
		fg := muted
		if a.selected == i {
			fg = blue
		}
		a.right(rect{w - 20 - locWidth, y + 4, locWidth, 24}, loc, 12, fg)
		body := h.Body
		if h.Location == "文件名" {
			body = filepath.Dir(h.Path)
		} else {
			body = strings.NewReplacer("\t", "  ·  ", "\n", "  ", "\r", "").Replace(body)
		}
		a.mark(rect{60, y + 28, w - 80, 23}, body, 14, text, a.words)
	}
	a.scrollbar(w-6, bodyY+5, a.height-bodyY-bottom-10, a.top, a.visible(), len(a.hits))
}
func (a *window) widthOf(s string, size int) int { return a.canvas.width(s, size) }
func (a *window) scrollbar(x, y, h, top, visible, total int) {
	if total <= visible || h < 16 {
		return
	}
	size := max(18, h*visible/total)
	a.fill(rect{x, y + (h-size)*top/(total-visible), 4, size}, 2, 0xc7d1e2)
}
func column(n int) string {
	s := ""
	for n++; n > 0; n = (n - 1) / 26 {
		s = string(rune('A'+(n-1)%26)) + s
	}
	return s
}
func (a *window) details() {
	h := a.current()
	if h == nil {
		return
	}
	x := a.split()
	w := a.width - x
	end := a.height - bottom
	a.fill(rect{x, bodyY, w, end - bodyY}, 0, panel)
	a.fill(rect{x, bodyY, 1, end - bodyY}, 0, border)
	a.icon(fileIcon(h.Path), x+16, 104, 36, 0)
	a.left(rect{x + 62, 100, w - 78, 24}, filepath.Base(h.Path), -16, ink)
	a.left(rect{x + 62, 124, w - 78, 19}, "修改于 "+time.Unix(0, h.MtimeNS).Format("2006-01-02  15:04"), 12, muted)
	loc := h.Location
	if loc == "文件名" {
		loc = "文档预览"
	}
	a.left(rect{x + 17, 150, w - 130, 28}, loc, -14, text)
	a.button("copy", rect{a.width - 112, 150, 96, 28}, "copy", "复制内容", plain)
	box := rect{x + 16, 184, w - 32, end - 184 - 78}
	a.outline(box, 7, white, border)
	inner := box.inset(10)
	restore := a.clip(inner)
	body := h.Body
	if h.Location == "文件名" {
		body = h.Preview
		if body == "" {
			body = stateName(h.State)
		}
	}
	icon := fileIcon(h.Path)
	if (icon == "sheet" || icon == "csv") && strings.Contains(body, "\t") && !strings.HasPrefix(body, "…") && h.Location != "文件名" {
		columns := strings.Split(body, "\t")
		rows := max(1, inner.h/30-1)
		a.detailMax = max(0, len(columns)-rows)
		a.detailTop = min(a.detailTop, a.detailMax)
		header := 0
		if len(h.Headings) == len(columns) {
			header = min(130, inner.w/3)
		}
		for j := -1; j < rows && j+a.detailTop < len(columns); j++ {
			y := inner.y + (j+1)*30
			if j%2 == 0 {
				a.fill(rect{inner.x, y, inner.w, 30}, 0, panel)
			}
			row := a.detailTop + j
			c, v, head := "列", "单元格内容", "首行"
			fg, size := muted, -13
			if j >= 0 {
				c = column(row)
				v = columns[row]
				if header != 0 {
					head = h.Headings[row]
				}
				fg = ink
				size = 14
			}
			a.left(rect{inner.x + 10, y, 36, 30}, c, 13, muted)
			if header != 0 {
				a.left(rect{inner.x + 48, y, header - 6, 30}, head, 13, text)
			}
			if j >= 0 {
				for _, word := range a.words {
					if strings.Contains(strings.ToLower(v), word) {
						fg = blue
						size = -14
						break
					}
				}
			}
			a.left(rect{inner.x + 48 + header, y, inner.w - header - 54, 30}, v, size, fg)
		}
		a.scrollbar(inner.x+inner.w-4, inner.y+30, inner.h-30, a.detailTop, rows, len(columns))
	} else {
		a.paragraphs(inner, h.Before, body, h.After)
	}
	restore()
	a.left(rect{x + 16, end - 76, w - 32, 28}, filepath.Dir(h.Path), 12, muted)
	a.button("path", rect{x + 14, end - 44, 98, 34}, "copy", "复制路径", plain)
	a.button("folder", rect{a.width - 236, end - 44, 104, 34}, "folder", "所在目录", outline)
	a.button("open", rect{a.width - 124, end - 44, 108, 34}, "open", "打开文件", primary)
}
func (a *window) paragraphs(r rect, before, body, after string) {
	type part struct {
		line  string
		focus bool
	}
	var lines []part
	win.SelectObject(a.dc, win.HGDIOBJ(a.font(15)))
	for i, s := range []string{before, body, after} {
		if s == "" {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, part{})
		}
		for _, line := range strings.Split(strings.ReplaceAll(s, "\t", "    "), "\n") {
			u := windows.StringToUTF16(strings.ReplaceAll(line, "\x00", " "))
			for len(u) > 1 {
				var fit int32
				var size win.SIZE
				win.GetTextExtentExPoint(a.dc, &u[0], int32(len(u)-1), a.px(r.w-24), &fit, nil, &size)
				fit = max(1, fit)
				if u[fit-1] >= 0xd800 && u[fit-1] <= 0xdbff && fit < int32(len(u)-1) {
					fit++
				}
				lines = append(lines, part{windows.UTF16ToString(u[:fit]), i == 1})
				u = u[fit:]
			}
		}
	}
	count := max(1, r.h/25)
	a.detailMax = max(0, len(lines)-count)
	a.detailTop = min(a.detailTop, a.detailMax)
	for i := a.detailTop; i < len(lines) && i < a.detailTop+count; i++ {
		line := lines[i]
		box := rect{r.x + 6, r.y + (i-a.detailTop)*25, r.w - 12, 25}
		if line.focus {
			a.mark(box, line.line, 15, ink, a.words)
		} else {
			a.left(box, line.line, 15, muted)
		}
	}
	a.scrollbar(r.x+r.w-4, r.y, r.h, a.detailTop, count, len(lines))
}
func stateName(s string) string {
	switch s {
	case "error":
		return "解析失败"
	case "partial":
		return "部分可搜"
	case "empty":
		return "无文字"
	case "pending":
		return "待处理"
	}
	return "已索引"
}
func (a *window) statusbar() {
	w, y := a.width, a.height-bottom
	a.fill(rect{1, y, w - 2, 1}, 0, border)
	st := a.state
	title, fg := "正在监听", green
	switch {
	case st.paused:
		title, fg = "已暂停", amber
	case st.scanning:
		title, fg = "扫描目录", blue
	case st.pending > 0:
		title, fg = "正在索引", blue
	case st.failed > 0:
		title, fg = "监听异常", amber
	case len(st.roots) == 0:
		title, fg = "未添加目录", muted
	}
	a.icon("dot", 18, y+14, 8, fg)
	a.left(rect{34, y, 76, bottom}, title, 13, text)
	a.fill(rect{114, y + 11, 1, 14}, 0, border)
	count := fmt.Sprintf("%d 份文档", st.total)
	if st.pending > 0 {
		count = fmt.Sprintf("%d / %d 份", st.total-st.pending, st.total)
	}
	n := a.widthOf(count, 13)
	a.left(rect{130, y, n + 6, bottom}, count, 13, muted)
	if st.issues > 0 {
		x := 150 + n
		r := rect{x, y + 3, 128, 30}
		a.add("issues", r)
		if a.hot == "issues" {
			a.fill(r, 6, 0xfff4e4)
		}
		a.icon("issue", x+6, y+10, 16, amber)
		a.left(rect{x + 28, y, 98, bottom}, fmt.Sprintf("待检查 %d", st.issues), 13, amber)
	}
	msg, clr := st.message, amber
	if a.toast != "" {
		msg, clr = a.toast, blue
	}
	a.center(rect{296 + n, y, w - 552 - n, bottom}, msg, 13, clr)
	if st.paused {
		a.button("pause", rect{w - 246, y + 3, 74, 30}, "play", "继续", plain)
	} else {
		a.button("pause", rect{w - 246, y + 3, 74, 30}, "pause", "暂停", plain)
	}
	a.button("refresh", rect{w - 170, y + 3, 74, 30}, "refresh", "刷新", plain)
	a.fill(rect{w - 90, y + 10, 1, 16}, 0, border)
	a.button("diagnose", rect{w - 82, y + 3, 74, 30}, "pulse", "诊断", plain)
}
func (a *window) popup() {
	if a.menu == "formats" {
		a.outline(rect{210, 86, 198, 32*len(types) + 12}, 8, white, border)
		for i, entry := range types {
			r := rect{215, 92 + i*32, 188, 32}
			id := fmt.Sprintf("type:%d", i)
			a.add(id, r)
			if a.hot == id || a.query.Ext == entry.ext {
				a.fill(r, 6, tint)
			}
			n := 0
			if entry.ext == "" {
				n = a.state.total
			} else {
				for _, e := range strings.Split(entry.ext, ",") {
					n += a.state.formats[e]
				}
			}
			a.left(rect{228, r.y, 114, 32}, entry.title, 14, text)
			a.right(rect{342, r.y, 49, 32}, fmt.Sprint(n), 13, muted)
		}
	} else {
		y := min(a.height-bottom-154, bodyY+(a.selected-a.top)*rowH+28)
		x := a.split() - 162
		a.outline(rect{x, y, 144, 146}, 8, white, border)
		for i, k := range []string{"open", "folder", "copy", "path"} {
			a.button("act:"+k, rect{x + 6, y + 5 + i*34, 132, 34}, []string{"open", "folder", "copy", "copy"}[i], []string{"打开文件", "所在目录", "复制内容", "复制路径"}[i], plain)
		}
	}
}
func (a *window) pageHeight() int {
	switch a.page {
	case "issues":
		return 56
	case "roots":
		return 50
	case "raw":
		return 22
	}
	return 42
}
func (a *window) pageRows() int { return max(1, (a.height-bottom-194)/a.pageHeight()) }
func (a *window) settings() {
	w := a.width
	title := map[string]string{"help": "查询语法", "roots": "索引目录", "diagnose": "运行诊断", "raw": "报告原文", "issues": "待检查"}[a.page]
	a.fill(rect{1, 56, w - 2, 1}, 0, border)
	a.fill(rect{1, 57, w - 2, a.height - bottom - 57}, 0, panel)
	x := max(20, (w-1000)/2)
	end := w - x
	a.button("back", rect{x, 74, 34, 34}, "prev", "", outline)
	a.left(rect{x + 48, 74, 155, 34}, title, -18, ink)
	switch a.page {
	case "roots":
		a.button("plus", rect{end - 116, 74, 116, 34}, "plus", "添加目录", primary)
	case "issues":
		a.button("all", rect{end - 240, 74, 104, 34}, "refresh", "重试全部", outline)
		a.button("failed", rect{end - 126, 74, 126, 34}, "refresh", "仅重试失败", primary)
	case "diagnose", "raw":
		a.button("diagnose", rect{end - 420, 74, 84, 34}, "refresh", "刷新", outline)
		if a.page == "raw" {
			a.button("diagnose", rect{end - 328, 74, 96, 34}, "pulse", "概览", outline)
		} else {
			a.button("raw", rect{end - 328, 74, 96, 34}, "", "报告原文", outline)
		}
		a.button("export", rect{end - 224, 74, 108, 34}, "export", "导出 JSON", outline)
		a.button("report", rect{end - 108, 74, 108, 34}, "copy", "复制报告", primary)
	}
	a.outline(rect{x, 124, w - 2*x, a.height - bottom - 178}, 8, white, border)
	n := a.pageRows()
	total := 0
	var raw []string
	switch a.page {
	case "roots":
		total = len(a.state.roots)
	case "issues":
		total = a.state.issues
	case "help":
		total = len(tips)
	case "diagnose":
		total = len(a.summary)
	case "raw":
		raw = strings.Split(a.diagnostic, "\n")
		total = len(raw)
	}
	if total == 0 {
		msg := "还没有索引目录"
		if a.page == "issues" {
			msg = "没有待检查的文档"
		}
		a.center(rect{x, a.height / 2, w - 2*x, 30}, msg, 15, muted)
	}
	for row := 0; row < n && row+a.pageOffset < total; row++ {
		h := a.pageHeight()
		y := 132 + h*row
		i := row + a.pageOffset
		r := rect{x + 9, y, w - 2*x - 18, h}
		if a.page != "raw" && row > 0 {
			a.fill(rect{x + 18, y, w - 2*x - 36, 1}, 0, line)
		}
		switch a.page {
		case "help", "diagnose":
			var k, v string
			col := 156
			if a.page == "help" {
				k, v = tips[i][0], tips[i][1]
				col = 247
			} else {
				k, v, _ = strings.Cut(a.summary[i], "|")
			}
			a.left(rect{x + 22, y, col - 10, h}, k, -14, text)
			a.left(rect{x + 22 + col, y, w - 2*x - col - 44, h}, v, 14, ink)
		case "roots":
			id := fmt.Sprintf("root:%d", i)
			a.add(id, r)
			if a.hot == id {
				a.fill(r, 6, panel)
			}
			a.icon("folder", x+22, y+15, 20, blue)
			a.left(rect{x + 56, y, w - 2*x - 167, h}, a.state.roots[i], 14, ink)
			a.button(fmt.Sprintf("remove:%d", i), rect{end - 86, y + 10, 68, 30}, "", "移除", danger)
		case "issues":
			if row >= len(a.issues) {
				break
			}
			item := a.issues[row]
			id := fmt.Sprintf("issue:%d", row)
			a.add(id, r)
			if a.hot == id {
				a.fill(r, 6, panel)
			}
			a.icon(fileIcon(item.Path), x+20, y+14, 28, 0)
			a.left(rect{x + 60, y + 5, w - 2*x - 175, 23}, filepath.Base(item.Path), -14, ink)
			a.left(rect{x + 60, y + 28, w - 2*x - 98, 22}, item.Message, 13, muted)
			a.right(rect{end - 120, y, 92, h}, stateName(item.State), 13, amber)
		case "raw":
			a.left(rect{x + 20, y, w - 2*x - 40, h}, raw[i], 14, text)
		}
	}
	if a.page == "roots" {
		a.left(rect{x, a.height - bottom - 47, w - 2*x - 166, 34}, fmt.Sprintf("索引占用 %.1f MiB    ·    %s", fileSize(a.service.path)+fileSize(a.service.path+"-wal"), a.service.path), 13, muted)
	}
	if total > n {
		y := a.height - bottom - 46
		a.right(rect{end - 212, y, 130, 30}, fmt.Sprintf("%d – %d / %d", a.pageOffset+1, min(total, a.pageOffset+n), total), 13, muted)
		a.button("up", rect{end - 68, y, 30, 30}, "prev", "", outline)
		a.button("down", rect{end - 32, y, 30, 30}, "next", "", outline)
	}
}
