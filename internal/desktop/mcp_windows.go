package desktop

import (
	"fmt"
	"path/filepath"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/agent"
)

const codexMCP = "[mcp_servers.susearch]\nurl = \"" + agent.URL + "\"\nbearer_token_env_var = \"SUSEARCH_MCP_TOKEN\"\n"

func (a *window) startMCP(p preferences) error {
	key, err := agent.Token(p.MCPToken)
	if err != nil {
		return err
	}
	a.mcp, err = agent.Start(a.service, key)
	return err
}

func (a *window) toggleMCP() error {
	p := a.prefs
	p.MCPEnabled = !p.MCPEnabled
	if p.MCPEnabled {
		token, err := agent.NewToken()
		if err != nil {
			return err
		}
		p.MCPToken = token
		if err := a.startMCP(p); err != nil {
			return err
		}
	} else {
		a.mcp.Close()
		a.mcp = nil
		p.MCPToken = ""
	}
	if err := savePreferences(filepath.Dir(a.service.Path()), p); err != nil {
		if p.MCPEnabled {
			a.mcp.Close()
			a.mcp = nil
		} else {
			a.prefs = p
		}
		return fmt.Errorf("MCP 已停止，但设置未保存。请在下次启动前检查设置文件权限。\n%w", err)
	}
	a.prefs = p
	return nil
}

func (a *window) mcpStatus() string {
	switch {
	case a.mcp.Active():
		return "运行中"
	case a.prefs.MCPEnabled:
		return "启动失败"
	default:
		return "已关闭"
	}
}

func (a *window) mcpAction(i int) {
	if i != 0 && !a.mcp.Active() {
		return
	}
	a.mcpFocus = i
	switch i {
	case 0:
		if err := a.toggleMCP(); err != nil {
			a.settingsError(err)
		}
	case 1:
		a.copy(agent.URL)
	case 2:
		key, err := agent.Token(a.prefs.MCPToken)
		if err != nil {
			a.settingsError(err)
			return
		}
		a.copy(key)
	case 3:
		a.copy(codexMCP)
	}
}

func (a *window) mcpKey(k int) bool {
	switch k {
	case win.VK_TAB, win.VK_UP, win.VK_DOWN:
		n := 1
		if a.mcp.Active() {
			n = 4
		}
		step := 1
		if k == win.VK_UP || k == win.VK_TAB && win.GetKeyState(win.VK_SHIFT) < 0 {
			step = -1
			if a.mcpFocus < 0 {
				a.mcpFocus = 0
			}
		}
		a.mcpFocus = (a.mcpFocus + n + step) % n
	case win.VK_SPACE, win.VK_RETURN:
		if a.mcpFocus >= 0 {
			a.mcpAction(a.mcpFocus)
		}
	default:
		return false
	}
	a.redraw()
	return true
}

func (a *window) drawMCP() {
	box, _ := a.settingsBox()
	x, y, w := box.x, box.y, box.w
	h := clamp((a.height-y-bottom-48)/4, 52, 80)
	box.h = h*4 + 2
	right := x + w - 20
	a.button("back", rect{x, y - 44, 34, 34}, "prev", "", outline)
	a.left(rect{x + 48, y - 44, 195, 34}, "Agent / MCP", -18, ink)
	fg := muted
	if a.mcp.Active() {
		fg = blue
	} else if a.prefs.MCPEnabled {
		fg = red
	}
	a.right(rect{right - 180, y - 44, 198, 34}, a.mcpStatus(), 13, fg)
	a.outline(box, 9, white, border)
	rows := [4][3]string{
		{"允许本机 Agent 检索", "可读取所有已索引目录中的文件路径和正文", ""},
		{"服务地址 · Streamable HTTP", agent.URL, "复制地址"},
		{"访问令牌 · Bearer", "关闭 MCP 后，当前令牌失效", "复制令牌"},
		{"Codex 配置", "将令牌保存为用户环境变量 SUSEARCH_MCP_TOKEN", "复制配置"},
	}
	if a.prefs.MCPEnabled && !a.mcp.Active() {
		rows[0][1] = "请检查端口 17326 和当前账户，再关闭并重新开启"
	}
	for i, row := range rows {
		ry := y + 1 + i*h
		cy := ry + h/2
		if i > 0 {
			a.fill(rect{x + 20, ry, w - 40, 1}, 0, line)
		}
		id := fmt.Sprintf("mcp:%d", i)
		r := rect{x + 4, ry + 2, w - 8, h - 4}
		if i == 0 {
			if a.hot == id {
				a.fill(r, 6, hover)
			}
			if a.mcpFocus == i {
				a.outline(r, 6, white, blue)
			}
			a.add(id, r)
			a.drawToggle(right, cy, a.prefs.MCPEnabled)
		} else {
			b := rect{right - 104, cy - 16, 104, 32}
			if !a.mcp.Active() {
				a.fill(b, 6, panel)
				a.center(b, row[2], 14, muted)
			} else {
				kind := outline
				if a.mcpFocus == i {
					kind = primary
				}
				a.button(id, b, "", row[2], kind)
			}
		}
		a.left(rect{x + 20, cy - 22, w - 160, 22}, row[0], -15, ink)
		a.left(rect{x + 20, cy + 1, w - 160, 21}, row[1], 13, text)
	}
	a.left(rect{x + 4, y + box.h + 6, w - 8, 26}, "仅向可信客户端提供令牌。客户端可能会把检索结果发送给云端模型。", 13, text)
}
