package desktop

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/catalog"
	"github.com/wlyzqm/SuSearch/internal/crashlog"
	"github.com/wlyzqm/SuSearch/internal/winshell"
	"golang.org/x/sys/windows"
)

func collectReport(s *catalog.Service) map[string]any {
	report := s.Report()
	previous := crashlog.Previous(s.Path())
	if previous != nil {
		report["last_abnormal_exit"] = previous
	}
	report["access"] = winshell.AccessReport(s.Path())
	report["identity"] = winshell.DesktopIdentity()
	return report
}

func (a *window) showReport(report map[string]any) {
	previous, _ := report["last_abnormal_exit"].(map[string]any)
	access := report["access"].(map[string]any)
	identity := report["identity"].(map[string]any)
	report["tray"] = a.trayReport()
	report["index_types"] = a.prefs.IndexTypes
	report["mcp"] = map[string]any{"enabled": a.prefs.MCPEnabled, "active": a.mcp.Active(), "requests": a.mcp.Requests()}
	mode := a.textMode
	if mode == "" {
		mode = "system"
	}
	report["desktop"] = map[string]any{"elevated": windows.GetCurrentProcessToken().IsElevated(), "login_start": a.loginStart, "close_to_tray": a.prefs.CloseToTray, "hotkey_enabled": a.prefs.Hotkey != "", "text_mode": mode, "font": a.family}
	report["window"] = map[string]any{"width": a.width, "height": a.height, "scale": float64(a.dpi) / 96, "maximized": win.IsZoomed(a.hwnd), "last_open_win32": a.lastOpenError, "opening": a.opening, "last_open_ms": a.lastOpenMS}
	data, _ := json.MarshalIndent(report, "", "  ")
	a.diagnostic = string(data)
	env := report["runtime"].(map[string]any)
	idx := report["index"].(map[string]any)
	for _, key := range []string{"avg_kib_per_file", "reusable_mib"} {
		if idx[key] == nil {
			idx[key] = "—"
		}
	}
	st := a.state
	trayStatus := "重试中"
	if a.trayActive {
		trayStatus = "已连接"
	}
	user := "普通权限"
	if a.lowIL {
		user = "低完整性"
	} else if windows.GetCurrentProcessToken().IsElevated() {
		user = "管理员权限"
	}
	level := map[any]string{"low": "低", "medium": "中", "high": "高", "system": "系统", "unlabeled": "无标签", "unknown": "未知"}
	permission := func(v any) string {
		switch v {
		case "ok":
			return "正常"
		case "win32_2", "win32_3":
			return "未找到"
		case "win32_5":
			return "拒绝访问"
		}
		return fmt.Sprint(v)
	}
	a.summary = []string{
		fmt.Sprintf("构建版本|%s    ·    %s    ·    SQLite %v", version, runtime.Version(), env["sqlite"]),
		fmt.Sprintf("运行环境|%s    ·    托盘%s    ·    缩放 %d%%", user, trayStatus, a.dpi*100/96),
		fmt.Sprintf("完整性级别|进程 %s    ·    桌面 %s    ·    EXE %s    ·    目录 %s", level[identity["integrity"]], level[identity["shell_integrity"]], level[identity["exe_label"]], level[identity["dir_label"]]),
		fmt.Sprintf("登录自启|启动文件夹 %s    ·    当前用户 Run 项 %s", permission(access["startup_dir_add_file"]), permission(identity["hkcu_run_set_value"])),
		fmt.Sprintf("写入权限|索引目录 %s    ·    系统临时目录 %s", permission(access["index_dir_add_file"]), permission(access["system_temp_add_file"])),
		fmt.Sprintf("内存占用|%v MiB    ·    峰值 %v MiB    ·    系统可用 %v MiB", env["rss_mib"], env["peak_rss_mib"], env["available_mib"]),
		fmt.Sprintf("文档状态|已索引 %d    ·    待处理 %d    ·    待检查 %d", st.Total, st.Pending, st.Issues),
		fmt.Sprintf("待检查|解析失败 %d    ·    无文字 %d    ·    部分可搜 %d", st.States["error"], st.States["empty"], st.States["partial"]),
		fmt.Sprintf("索引占用|%v MiB    ·    WAL %v MiB    ·    磁盘可用 %v MiB", idx["db_mib"], idx["wal_mib"], idx["disk_free_mib"]),
		fmt.Sprintf("索引空间|每份约 %v KiB    ·    库内可复用 %v MiB", idx["avg_kib_per_file"], idx["reusable_mib"]),
		fmt.Sprintf("文件监听|监听中 %d    ·    不可用 %d    ·    变更队列 %d", st.Watching, st.Failed, a.service.Queued()),
		fmt.Sprintf("最近查询|%d 条结果    ·    %.2f ms", len(a.hits), a.duration),
		fmt.Sprintf("Agent / MCP|%s    ·    本次已授权请求 %d 次", a.mcpStatus(), a.mcp.Requests()),
	}
	if a.lowIL {
		a.summary = slices.Insert(a.summary, 3, "受限运行|退出后将可信 EXE 复制到工作区外的新个人文件夹，再双击运行")
	}
	skipped := report["unindexed"].(catalog.UnindexedStats)
	snapshot := "目录扫描快照"
	if skipped.Partial {
		snapshot = "统计未完成"
	}
	a.summary = slices.Insert(a.summary, 2, fmt.Sprintf("未索引|%d 份 · %s    已关闭 %d    暂不支持 %d    %s", skipped.Files, displayBytes(skipped.Bytes), skipped.Disabled, skipped.Unsupported, snapshot))
	if previous != nil {
		label := "未正常退出"
		if previous["type"] == "panic" || previous["type"] == "fatal_error" {
			label = "运行时错误"
		}
		a.summary = slices.Insert(a.summary, 1, fmt.Sprintf("最近异常|%v    ·    %s    ·    %v", previous["version"], label, previous["time"]))
	}
	watcher := report["watcher"].(map[string]any)
	runs := watcher["recent_runs"].([]catalog.RunStats)
	if cur, _ := watcher["current_run"].(*catalog.RunStats); cur != nil {
		runs = append([]catalog.RunStats{*cur}, runs...)
	}
	for _, run := range runs {
		if run.Processed > 0 || len(runs) == 1 {
			a.summary = append(a.summary, fmt.Sprintf("索引更新|处理 %d 份    ·    %.2f 秒    ·    扫描 %.2f 秒", run.Processed, run.MS/1000, run.ScanMS/1000))
			break
		}
	}
	for _, item := range skipped.ByType {
		label := "." + item.Ext
		switch item.Ext {
		case "(none)":
			label = "无后缀"
		case "(other)":
			label = "其他后缀"
		}
		reason := "暂不支持"
		if item.Reason == "disabled" {
			reason = "已关闭"
		}
		a.summary = append(a.summary, fmt.Sprintf("%s|%d 份    ·    %s    ·    %s", strings.ToUpper(label), item.Files, displayBytes(item.Bytes), reason))
	}
}

func displayBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	if n < 1<<30 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.2f GiB", float64(n)/(1<<30))
}
