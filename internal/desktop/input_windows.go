package desktop

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lxn/win"
)

func (a *window) key(k int) bool {
	ctrl := win.GetKeyState(win.VK_CONTROL) < 0
	if ctrl && k == win.VK_OEM_COMMA {
		a.click("preferences")
		return true
	}
	if a.page == "preferences" && a.settingsKey(k) {
		return true
	}
	if a.page == "filetypes" && a.typeKey(k, ctrl) {
		return true
	}
	if a.page == "mcp" && a.mcpKey(k) {
		return true
	}
	if (a.page == "help" || a.page == "shortcuts") && (k == win.VK_TAB || k == win.VK_LEFT || k == win.VK_RIGHT) {
		if a.page == "help" {
			a.click("shortcuts")
		} else {
			a.click("help")
		}
		return true
	}
	if ctrl {
		switch k {
		case 'F', 'L', 'K', 'A':
			a.page = ""
			a.menu = ""
			win.SetFocus(a.edit)
			win.SendMessage(a.edit, win.EM_SETSEL, 0, ^uintptr(0))
			a.redraw()
			return true
		case 'C':
			if win.GetFocus() != a.edit {
				a.click("path")
				return true
			}
		case 'V':
			win.SetFocus(a.edit)
			return false
		}
	}
	switch k {
	case win.VK_ESCAPE:
		switch {
		case a.menu != "":
			a.menu = ""
		case a.page != "":
			a.back()
		default:
			a.click("clear")
		}
		a.redraw()
	case win.VK_F1:
		a.click("help")
	case win.VK_F4:
		a.click("preview")
	case win.VK_F5:
		if a.page == "diagnose" {
			a.click("diagnose")
		} else {
			a.click("refresh")
		}
	case win.VK_F12:
		a.click("diagnose")
	case win.VK_RETURN:
		if a.page == "" {
			a.open(ctrl)
		}
	case win.VK_UP, win.VK_DOWN, win.VK_PRIOR, win.VK_NEXT:
		step := 1
		if k == win.VK_PRIOR || k == win.VK_NEXT {
			step = a.visible()
		}
		if k == win.VK_UP || k == win.VK_PRIOR {
			step = -step
		}
		if a.page != "" {
			a.scrollPage(step)
		} else {
			a.selected = clamp(a.selected+step, 0, len(a.hits)-1)
			a.detailTop = 0
			a.ensureSelected()
		}
		a.redraw()
	default:
		if win.GetFocus() != a.edit && !ctrl && k >= 32 && k < 256 && a.page == "" {
			win.SetFocus(a.edit)
			return false
		}
		return false
	}
	return true
}
func (a *window) requestIndex(kind, path string) bool {
	if !a.service.Request(kind, path) {
		a.flash("索引任务较多，请稍后重试")
		return false
	}
	return true
}

func (a *window) click(id string) {
	defer a.redraw()
	oldMenu := a.menu
	a.menu = ""
	if oldMenu != "" && !strings.HasPrefix(id, "type:") && !strings.HasPrefix(id, "act:") {
		return
	}
	id = strings.TrimPrefix(id, "act:")
	key, arg, _ := strings.Cut(id, ":")
	i, _ := strconv.Atoi(arg)
	switch key {
	case "close":
		win.PostMessage(a.hwnd, win.WM_CLOSE, 0, 0)
	case "min":
		win.ShowWindow(a.hwnd, win.SW_MINIMIZE)
	case "max":
		if win.IsZoomed(a.hwnd) {
			win.ShowWindow(a.hwnd, win.SW_RESTORE)
		} else {
			win.ShowWindow(a.hwnd, win.SW_MAXIMIZE)
		}
	case "back":
		a.back()
	case "input":
		a.page = ""
		win.SetFocus(a.edit)
	case "clear":
		sendText(a.edit, win.WM_SETTEXT, 0, str(""))
		win.SetFocus(a.edit)
	case "scope":
		a.query.Scope = arg
		a.queue()
	case "match":
		a.query.MatchAll = i == 1
		a.queue()
	case "formats":
		a.menu = key
	case "type":
		a.query.Ext = types[i].ext
		a.queue()
	case "preview":
		a.preview = !a.preview
	case "prev", "next":
		if a.newQuery {
			return
		}
		if key == "next" && a.more {
			a.query.Offset += a.query.Limit
		} else if key == "prev" && a.query.Offset > 0 {
			a.query.Offset -= a.query.Limit
		} else {
			return
		}
		a.newQuery = true
		a.top = 0
		a.selected = 0
		a.detailTop = 0
		a.search()
	case "row":
		a.selected = i
		a.detailTop = 0
		win.SetFocus(a.hwnd)
	case "open", "folder":
		a.open(key == "folder")
	case "path", "copy":
		if h := a.current(); h != nil {
			v := h.Path
			if key == "copy" {
				v = h.Body
				if h.Location == "文件名" && h.Preview != "" {
					v = h.Preview
				}
			}
			a.copy(v)
		}
	case "plus":
		if folder := chooseFolder(a.hwnd, "选择要建立索引的文档目录"); folder != "" && a.requestIndex("add", folder) {
			a.page = ""
			a.flash("目录已加入索引队列")
			win.SetFocus(a.edit)
		}
	case "remove":
		if i < len(a.state.Roots) {
			folder := a.state.Roots[i]
			if win.MessageBox(a.hwnd, str("移除此目录的索引？原文件会保留。\n\n"+folder), str(appName), win.MB_YESNO|win.MB_ICONQUESTION) == win.IDYES && a.requestIndex("remove", folder) {
				a.pageOffset = 0
				a.flash("已提交移除请求")
			}
		}
	case "issue":
		if i < len(a.issues) {
			a.launch("file", a.issues[i].Path)
		}
	case "root":
		if i < len(a.state.Roots) {
			a.launch("directory", a.state.Roots[i])
		}
	case "pause", "refresh", "failed", "all":
		if a.requestIndex(key, "") && (key == "all" || key == "failed") {
			a.page = ""
			a.flash("已加入重试队列")
		}
	case "preferences":
		a.showPanel("preferences")
	case "setting":
		a.changeSetting(i)
	case "mcp":
		if a.page == "mcp" {
			a.mcpAction(i)
		}
	case "category", "extension", "groupcheck", "resettypes", "applytypes":
		if a.page == "filetypes" {
			a.typeAction(key, i)
		}
	case "font":
		a.chooseTextMode(i)
	case "quit":
		a.exitApp()
	case "sample":
		a.page = ""
		a.query.Scope, a.query.Ext, a.query.MatchAll = "all", "", false
		win.SetFocus(a.edit)
		sendText(a.edit, win.WM_SETTEXT, 0, str(examples[i].query))
		win.SendMessage(a.edit, win.EM_SETSEL, ^uintptr(0), ^uintptr(0))
	case "help", "shortcuts", "roots", "diagnose", "raw", "issues":
		if key == "diagnose" && a.page != "diagnose" && a.page != "raw" {
			a.diagnosticParent = ""
			if a.page == "preferences" {
				a.diagnosticParent = "preferences"
			}
		}
		a.page = key
		a.pageOffset = 0
		win.SetFocus(a.hwnd)
		if key == "diagnose" {
			a.diagnostic, a.summary = "", nil
		}
		if key == "issues" {
			a.issues = nil
		}
		if key == "issues" || key == "diagnose" || key == "roots" {
			a.readPage()
		}
	case "report":
		a.copy(a.diagnostic)
	case "export":
		folder := chooseFolder(a.hwnd, "选择诊断报告保存目录")
		if folder != "" {
			path := filepath.Join(folder, time.Now().Format("SuSearch-20060102-150405.json"))
			if err := os.WriteFile(path, []byte(a.diagnostic), 0600); err != nil {
				a.flash(err.Error())
			} else {
				a.flash("已导出 " + filepath.Base(path))
			}
		}
	case "up":
		a.scrollPage(-a.pageRows())
	case "down":
		a.scrollPage(a.pageRows())
	}
}
