// Package filetype is the shared list for scanning, extraction and the desktop.
// Bit positions are process-local. Only extension names are saved to disk.
package filetype

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"path/filepath"
	"strings"
)

type Group struct {
	Name string
	Exts []string
	kind string
}

// Groups is in settings and search-filter order. Do not mutate these slices.
var Groups = []Group{
	{"Word 文档", strings.Fields("doc docx docm dot dotx dotm"), "word"},
	{"Excel 表格", strings.Fields("xls xlsx xlsm xlt xltx xltm"), "sheet"},
	{"演示文稿", strings.Fields("ppt pptx pptm pps ppsx ppsm pot potx potm"), "slides"},
	{"WPS 文档", strings.Fields("wps et dps"), "wps"},
	{"PDF 文档", []string{"pdf"}, "pdf"},
	{"文本文件", strings.Fields("txt md markdown rtf"), "text"},
	{"CSV / TSV", strings.Fields("csv tsv"), "csv"},
	{"网页", strings.Fields("html htm"), "html"},
	{"邮件", strings.Fields("eml msg"), "mail"},
	{"数据与日志", strings.Fields("json jsonl xml sql log"), "tech"},
	{"配置文件", strings.Fields("yaml yml ini conf properties toml cfg"), "tech"},
	{"源代码", strings.Fields("go rs java kt c h cpp hpp cs py js jsx ts tsx vue css php"), "tech"},
}

type Selection uint64

var (
	flags    = make(map[string]Selection)
	defaults Selection
	kinds    = make(map[string]string)
)

func init() {
	for _, group := range Groups {
		for _, ext := range group.Exts {
			if len(flags) == 64 || flags[ext] != 0 {
				panic("invalid file type table: " + ext)
			}
			flags[ext] = 1 << len(flags)
			kinds[ext] = group.kind
			if group.kind != "tech" {
				defaults |= flags[ext]
			}
		}
	}
}

func Ext(path string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
}

func Supported(ext string) bool             { return flags[ext] != 0 }
func Default() Selection                    { return defaults }
func Technical(ext string) bool             { return kinds[ext] == "tech" }
func (s Selection) Enabled(ext string) bool { return s&flags[ext] != 0 }
func (s Selection) Count() int              { return bits.OnesCount64(uint64(s)) }

func Select(exts []string) Selection {
	var s Selection
	for _, ext := range exts {
		s |= flags[ext]
	}
	return s
}

func (s Selection) Extensions() []string {
	out := make([]string, 0, s.Count())
	for _, group := range Groups {
		for _, ext := range group.Exts {
			if s.Enabled(ext) {
				out = append(out, ext)
			}
		}
	}
	return out
}

func (s Selection) MarshalJSON() ([]byte, error) { return json.Marshal(s.Extensions()) }
func (s *Selection) UnmarshalJSON(data []byte) error {
	var exts []string
	if err := json.Unmarshal(data, &exts); err != nil {
		return err
	}
	if exts == nil {
		return fmt.Errorf("文件类型列表不能为空值")
	}
	for _, ext := range exts {
		if !Supported(ext) {
			return fmt.Errorf("不支持的文件类型 %q", ext)
		}
	}
	*s = Select(exts)
	return nil
}

// WPS files follow their corresponding Office family for previews.
func Kind(ext string) string {
	switch ext {
	case "wps":
		return "word"
	case "et":
		return "sheet"
	case "dps":
		return "slides"
	case "rtf":
		return "rtf"
	}
	return kinds[ext]
}
func IsTable(ext string) bool { k := Kind(ext); return k == "sheet" || k == "csv" }
func HasContext(ext string) bool {
	switch Kind(ext) {
	case "word", "text", "rtf", "html", "mail", "tech":
		return true
	}
	return false
}
