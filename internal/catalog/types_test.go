package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wlyzqm/SuSearch/internal/filetype"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func TestTypeSelectionAndOfflineCleanup(t *testing.T) {
	s, root := testService(t, false)
	p := filepath.Join(root, "消息.TXT")
	writeDoc(t, p, "文本标题")
	writeDoc(t, filepath.Join(root, "文档.md"), "文档标题")
	runIndex(t, s, "index")
	if err := os.Rename(root, root+"-offline"); err != nil {
		t.Fatal(err)
	}
	s.SetTypes(filetype.Select([]string{"md"}))
	runIndex(t, s, "refresh")
	checkContent(t, s, "文本标题", 0)
	checkContent(t, s, "文档标题", 1)
	if st := s.Snapshot(); st.Total != 1 || st.Formats["md"] != 1 {
		t.Fatal(st)
	}

	if err := os.Rename(root+"-offline", root); err != nil {
		t.Fatal(err)
	}
	writeDoc(t, p, "更新文本")
	runIndex(t, s, "change", p)
	checkContent(t, s, "更新文本", 0)
	s.SetTypes(0)
	runIndex(t, s, "refresh")
	if st := s.Snapshot(); st.Total != 0 || len(st.Roots) != 1 {
		t.Fatal(st)
	}
	s.SetTypes(filetype.Default())
	run := runIndex(t, s, "refresh")
	if run.Processed != 2 {
		t.Fatal(run)
	}
	checkContent(t, s, "更新文本", 1)

	// Enabling technical text scans existing files and accepts later saves.
	sql := filepath.Join(root, "查询.SQL")
	writeDoc(t, sql, "SELECT '报价记录'")
	s.SetTypes(filetype.Select([]string{"sql", "json"}))
	runIndex(t, s, "refresh")
	checkContent(t, s, "报价记录", 1)
	j := filepath.Join(root, "数据.json")
	writeDoc(t, j, `{"title":"存档事件"}`)
	runIndex(t, s, "change", j)
	checkContent(t, s, "存档事件", 1)

	// Even the initial default must prune types a previous session indexed.
	newService := New(s.ctx, s.db, s.path)
	defer newService.Close()
	runIndex(t, newService, "refresh")
	checkContent(t, newService, "存档事件", 0)
	checkContent(t, newService, "报价记录", 0)
	checkContent(t, newService, "更新文本", 1)
}

func TestUnindexedSnapshot(t *testing.T) {
	s, root := testService(t, false)
	for name, body := range map[string]string{
		"合同.txt": "selected", "~$temp.docx": "ignored",
		"需求.JSON": "12345", "补充.json": "67", "程序.Exe": "123",
		"无后缀": "1", ".secret": "2", "文档.隐私": "3", "文档.123456789": "4",
	} {
		writeDoc(t, filepath.Join(root, name), body)
	}
	s.SetTypes(filetype.Select([]string{"txt"}))
	runIndex(t, s, "index")
	get := func() UnindexedStats { return s.Report()["unindexed"].(UnindexedStats) }
	summary := get()
	if summary.Files != 7 || summary.Bytes != 14 || summary.Disabled != 2 || summary.Unsupported != 5 ||
		summary.Roots != 1 || summary.Partial || len(summary.ByType) != 4 || summary.ByType[0] != (SkippedType{"json", "disabled", 2, 7}) {
		t.Fatalf("%+v", summary)
	}
	data, err := json.Marshal(summary)
	if err != nil || strings.Contains(string(data), "secret") || strings.ContainsAny(string(data), "隐私文档需求程序") || strings.Contains(string(data), "123456789") {
		t.Fatalf("private data in export: %s", data)
	}
	// No per-file list for unsupported files: F5 updates the snapshot.
	newFile := filepath.Join(root, "新建.EXE")
	writeDoc(t, newFile, "00")
	runIndex(t, s, "change", newFile)
	if get().Files != 7 {
		t.Fatal(get())
	}
	other := t.TempDir()
	writeDoc(t, filepath.Join(other, "新文件.json"), "0000")
	if err := index.Add(s.db, other); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "add")
	if got := get(); got.Roots != 2 || got.Files != 8 || got.Bytes != 18 {
		t.Fatal(got)
	}
	runIndex(t, s, "refresh")
	if got := get(); got.Roots != 2 || got.Files != 9 || got.Bytes != 20 {
		t.Fatal(got)
	}
	if err := index.Remove(s.db, root); err != nil {
		t.Fatal(err)
	}
	if err := s.refreshCounts(); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.Roots != 1 || got.Files != 1 || got.Bytes != 4 || len(s.skipped) != 1 {
		t.Fatal(got)
	}
}

func TestUnindexedBoundAndExclusions(t *testing.T) {
	s, root := testService(t, false)
	s.path = filepath.Join(root, "custom.db")
	for _, name := range []string{"custom.db", "custom.db-wal", "custom.db.running", "custom.db.crash.log", "Settings.JSON", "mcp.token", "~$合同.tmp"} {
		writeDoc(t, filepath.Join(root, name), "hidden")
	}
	if s.excluded(filepath.Join(root, "child", "settings.json")) {
		t.Fatal("excluded unrelated file")
	}
	for i := range maxUnknownTypes + 10 {
		writeDoc(t, filepath.Join(root, fmt.Sprintf("data.ext%d", i)), "123")
	}
	writeDoc(t, filepath.Join(root, "notselected.md"), "123")
	s.SetTypes(0)
	runIndex(t, s, "refresh")
	summary := s.Report()["unindexed"].(UnindexedStats)
	if summary.Disabled != 1 || summary.Unsupported != maxUnknownTypes+10 || len(summary.ByType) != maxUnknownTypes+2 || summary.ByType[0] != (SkippedType{otherType, "unsupported", 10, 30}) {
		t.Fatalf("%+v", summary)
	}
}

func TestLiveTypeChangeWhilePaused(t *testing.T) {
	s, root := testService(t, true)
	waitStatus(t, s, func(st Status) bool { return st.Revision > 0 })
	p := filepath.Join(root, "正文.txt")
	writeDoc(t, p, "本地正文")
	s.notify(p)
	waitStatus(t, s, func(st Status) bool { return st.States["ready"] == 1 })
	s.Request("pause", "")
	waitStatus(t, s, func(st Status) bool { return st.Paused })
	s.SetTypes(0)
	waitStatus(t, s, func(st Status) bool { return st.Paused && st.Total == 0 })
	checkContent(t, s, "本地正文", 0)
	s.SetTypes(filetype.Default())
	s.Request("pause", "")
	waitStatus(t, s, func(st Status) bool { return !st.Paused && st.States["ready"] == 1 })
	checkContent(t, s, "本地正文", 1)
	s.SetTypes(0)
	waitStatus(t, s, func(st Status) bool { return st.Total == 0 })
	if got := s.Report()["unindexed"].(UnindexedStats); got.Disabled != 1 || got.Files != 1 {
		t.Fatal(got)
	}
}

func TestSkipDependencyTrees(t *testing.T) {
	s, root := testService(t, false)
	write := func(name string) string {
		p := filepath.Join(root, name, "lib", "readme.md")
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		writeDoc(t, p, "组件说明")
		return p
	}
	dep := write("node_modules")
	vcs := write(".git")
	write("node_modules_backup")

	// A previously indexed document below an excluded tree should disappear.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := index.Register(tx, root, dep, 0, 1, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "refresh")
	checkContent(t, s, "组件说明", 1)
	runIndex(t, s, "change", dep, filepath.Dir(vcs))
	if st := s.Snapshot(); st.Total != 1 || s.Report()["unindexed"].(UnindexedStats).Files != 0 {
		t.Fatal(st)
	}

	if err := index.Remove(s.db, root); err != nil {
		t.Fatal(err)
	}
	if err := index.Add(s.db, filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	runIndex(t, s, "refresh")
	checkContent(t, s, "组件说明", 1)
	writeDoc(t, dep, "手动加入")
	runIndex(t, s, "change", dep)
	checkContent(t, s, "手动加入", 1)
}
