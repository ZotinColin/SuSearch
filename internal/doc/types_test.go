package doc

import (
	"strings"
	"testing"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

func TestAdditionalFormats(t *testing.T) {
	for _, g := range filetype.Groups {
		for _, ext := range g.Exts {
			if filetype.Technical(ext) {
				expectUnits(t, sample(t, ext, []byte("key = 7\r\n\n合同_123 // a < b")), "第 1 行|key = 7", "第 3 行|合同_123 // a < b")
			}
		}
	}
	expectUnits(t, sample(t, "HTM", []byte("<html><style>hidden</style><p>SIT <b>验收</b></p><script>more</script></html>")), "第 1 段|SIT 验收")
	expectUnits(t, sample(t, "rtf", []byte("{\\rtf1\\ansi text}")), "第 1 段|text")
	expectUnits(t, sample(t, "wps", sitDocument(512, false, false)), "第 1 段|SIT 测试报告", "第 2 段|签收确认!")
	for _, ext := range []string{"dotm", "docm", "dotx", "wps"} {
		expectUnits(t, zipSample(t, ext, map[string]string{"word/document.xml": "<p><t>合同</t></p>", "word/vbaProject.bin": "macro"}), "第 1 段|合同")
	}
	for _, ext := range []string{"potx", "ppsm", "pptm", "dps"} {
		expectUnits(t, zipSample(t, ext, map[string]string{"ppt/slides/slide1.xml": "<sld><p><t>售前</t></p></sld>"}), "第 1 页|售前")
	}
	for _, ext := range []string{"xltx", "xltm", "et"} {
		expectUnits(t, zipSample(t, ext, map[string]string{"xl/worksheets/sheet1.xml": "<worksheet><row><c><v>12</v></c></row></worksheet>"}), "Sheet1 · 第 1 行|12")
	}
}

func TestLongTechnicalText(t *testing.T) {
	long := strings.Repeat("文", techChunk) + "尾部"
	var b strings.Builder
	warn, err := technicalText(strings.NewReader(long+"\r\nSELECT"), func(at, s string) error {
		if s == "SELECT" {
			if at != "第 2 行" {
				t.Fatal(at)
			}
		} else {
			if at != "第 1 行" {
				t.Fatal(at)
			}
			b.WriteString(s)
		}
		return nil
	})
	if warn != "" || err != nil || b.String() != long {
		t.Fatal(warn, err, b.Len())
	}
	n := 0
	warn, err = technicalText(strings.NewReader(strings.Repeat("a\n", techLines+1)), func(at, s string) error { n++; return nil })
	if err != nil || warn == "" || n != techLines {
		t.Fatal(warn, err, n)
	}
}
