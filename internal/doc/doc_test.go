package doc

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

func sample(t testing.TB, ext string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "测试."+ext)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func zipSample(t testing.TB, ext string, parts map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for part, body := range parts {
		f, err := z.Create(part)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return sample(t, ext, buf.Bytes())
}

func expectUnits(t *testing.T, path string, want ...string) {
	t.Helper()
	var got []string
	warn, err := Extract(path, func(at, body string) error {
		got = append(got, at+"|"+body)
		return nil
	})
	if err != nil || warn != "" || !slices.Equal(got, want) {
		t.Fatalf("warning=%q err=%v units=%.512q want=%.512q", warn, err, got, want)
	}
}

func TestTextAndCSV(t *testing.T) {
	for _, ext := range []string{"exe", "dll", "zip", "bak", ""} {
		if Supported(ext) {
			t.Fatal(ext)
		}
	}
	pre := strings.Repeat("x", 131071)
	gb, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(pre + "\n合同𠀀"))
	if err != nil {
		t.Fatal(err)
	}
	expectUnits(t, sample(t, "TXT", gb), "第 1 行|"+pre, "第 2 行|合同𠀀")
	expectUnits(t, sample(t, "md", []byte(pre+"合同\r\rA")), "第 1 行|"+pre+"合同", "第 3 行|A")
	expectUnits(t, sample(t, "txt", []byte("\xef\xbb\xbf采购")), "第 1 行|采购")
	for _, order := range []unicode.Endianness{unicode.BigEndian, unicode.LittleEndian} {
		for _, bom := range []unicode.BOMPolicy{unicode.UseBOM, unicode.IgnoreBOM} {
			b, err := unicode.UTF16(order, bom).NewEncoder().Bytes([]byte("SIT-123\t合同\r\n\n备注"))
			if err != nil {
				t.Fatal(err)
			}
			expectUnits(t, sample(t, "tsv", b), "第 1 行|SIT-123\t合同", "第 3 行|备注")
		}
	}
	rows := "甲,\"带,逗号\",\"跨\r\n行\",\"双\"\"引号\"\r\n\r\n乙,\t值\n"
	expectUnits(t, sample(t, "csv", []byte(rows)), "第 1 行|甲\t带,逗号\t跨\n行\t双\"引号", "第 3 行|乙\t 值")
}

func TestWordAndPresentation(t *testing.T) {
	doc := zipSample(t, "doc", map[string]string{
		"word/document.xml": `<w:document xmlns:w="w"><w:p/><w:p><w:r><w:t>采</w:t></w:r><w:t>购合同</w:t><w:tab/><w:t>深圳 &amp; 广州</w:t></w:p><w:tbl><w:p><w:t>合同编号</w:t></w:p></w:tbl></w:document>`,
		"word/header2.xml":  "<hdr><p><t>归档</t></p></hdr>",
		"word/footer1.xml":  "<ftr><p><t>盖章</t></p></ftr>",
	})
	expectUnits(t, doc, "第 2 段|采购合同\t深圳 & 广州", "第 3 段|合同编号", "页脚 1 · 第 1 段|盖章", "页眉 2 · 第 1 段|归档")
	ppt := zipSample(t, "PPTX", map[string]string{
		"ppt/presentation.xml":            `<p:presentation xmlns:p="ppt" xmlns:r="rel"><p:sldIdLst><p:sldId id="257" r:id="a"/><p:sldId id="256" r:id="b"/></p:sldIdLst><extLst><sldId id="257"/></extLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="b" Target="slides/slide1.xml"/><Relationship Id="a" Target="/ppt/slides/slide2.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           "<sld><p><t>更多</t></p></sld>",
		"ppt/slides/slide2.xml":           "<sld><p><t>A</t><t>BC</t></p><p><t>投标</t></p></sld>",
	})
	expectUnits(t, ppt, "第 1 页|ABC\n投标", "第 2 页|更多")
}

func TestExcelWorkbook(t *testing.T) {
	path := zipSample(t, "xlsm", map[string]string{
		"xl/workbook.xml":            `<workbook xmlns:r="rel"><workbookPr date1904="1"/><sheets><sheet name="订单" r:id="a"/><sheet name="日期" r:id="b"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="a" Target="worksheets/sheet2.xml"/><Relationship Id="b" Target="/xl/worksheets/sheet1.xml"/></Relationships>`,
		"xl/styles.xml":              `<styleSheet><numFmts><numFmt numFmtId="164" formatCode="yyyy年m月d日 h:mm"/><numFmt numFmtId="165" formatCode="000000"/></numFmts><cellStyleXfs><xf numFmtId="0"/></cellStyleXfs><cellXfs><xf numFmtId="0"/><xf numFmtId="164"/><xf numFmtId="14"/><xf numFmtId="165"/></cellXfs></styleSheet>`,
		"xl/sharedStrings.xml":       `<sst><si><t>另一条</t></si><si><r><t>深</t></r><r><t>圳</t></r><rPh><t>shenzhen</t></rPh></si></sst>`,
		"xl/worksheets/sheet2.xml":   `<worksheet><row r="485"><c r="B485" t="s"><v>1</v></c><c r="D485" t="inlineStr"><is><r><t>C</t></r><r><t>300</t></r></is></c><c r="E485"><f>6*13</f><v>78</v></c><c r="F485"><f>SUM(E485)</f><v/></c></row><row/><row><c t="s"><v>0</v></c><c t="b"><v>1</v></c><c s="3"><v>123</v></c></row></worksheet>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><row r="15"><c r="AA15" s="1"><v>1.5</v></c><c s="2"><v>2</v></c></row></worksheet>`,
	})
	expectUnits(t, path, "订单 · 第 485 行|\t深圳\t\tC300\t78\t=SUM(E485)", "订单 · 第 487 行|另一条\tTRUE\t000123", "日期 · 第 15 行|"+strings.Repeat("\t", 26)+"1904-01-02 12:00:00\t1904-01-03")
	path = zipSample(t, "xlsx", map[string]string{
		"xl/styles.xml":            `<styleSheet><cellXfs><xf numFmtId="14"/></cellXfs></styleSheet>`,
		"xl/worksheets/sheet3.xml": `<worksheet><row><c><v>59</v></c><c><v>60</v></c><c><v>61</v></c></row></worksheet>`,
	})
	expectUnits(t, path, "Sheet3 · 第 1 行|1900-02-28\t1900-02-29\t1900-03-01")
}

func TestSpill(t *testing.T) {
	ss := sharedStrings{memory: 8<<20 - 27}
	defer ss.close()
	values := []string{"甲", "乙", strings.Repeat("丙", 40000), "", "末"}
	for _, v := range values {
		if err := ss.add(v); err != nil {
			t.Fatal(err)
		}
	}
	if len(ss.cache) != 1 || ss.file == nil {
		t.Fatal("spill threshold")
	}
	if err := ss.out.Flush(); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{2, 4, 0, 3, 1} {
		v, err := ss.lookup(string('0' + rune(i)))
		if err != nil || v != values[i] {
			t.Fatal(i, err)
		}
	}
	path := ss.file.Name()
	ss.close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("spill not cleaned up")
	}
}

func TestPartialAfterTextLimit(t *testing.T) {
	// The same shared string can exceed the total budget without allocating
	// 128 MiB in the test process or fixture.
	const row = `<row><c t="s"><v>0</v></c></row>`
	path := zipSample(t, "xlsx", map[string]string{
		"xl/sharedStrings.xml":     "<sst><si><t>" + strings.Repeat("x", maxUnit) + "</t></si></sst>",
		"xl/worksheets/sheet1.xml": "<worksheet>" + strings.Repeat(row, maxText/maxUnit+1) + "</worksheet>",
	})
	n := 0
	warn, err := Extract(path, func(loc, body string) error {
		n += len(body)
		return nil
	})
	if err != nil || n != maxText || !strings.Contains(warn, "128 MiB") {
		t.Fatal(err, n, warn)
	}
}

func TestAlternateOfficeFormats(t *testing.T) {
	html := `<!DOCTYPE html><HTML><head><title>忽略</title></head><body><p>合同A <b>条款</b></p><script>忽略</script><style>忽略</style><table><tr><th colspan="2">编号</th><th>备注</th></tr><tr><td></td><td>SIT-1</td><td>完成&amp;签字</td></tr></table><p>落款</p></body></HTML>`
	b, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(html))
	if err != nil {
		t.Fatal(err)
	}
	expectUnits(t, sample(t, "doc", b), "第 1 段|合同A 条款", "表 1 · 第 1 行|编号\t\t备注", "表 1 · 第 2 行|\tSIT-1\t完成&签字", "第 2 段|落款")
	xml := `<?xml version="1.0" encoding="UTF-16"?><Workbook xmlns:ss="ss"><Worksheet ss:Name="应收"><Table><Row><Cell ss:MergeAcross="1"><Data>合同</Data></Cell><Cell><Data>金额</Data></Cell></Row><Row ss:Index="8"><Cell ss:Index="2"><Data>A&amp;B</Data></Cell><Cell><Data>137.80</Data></Cell></Row></Table></Worksheet></Workbook>`
	b, err = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	expectUnits(t, sample(t, "xlsx", b), "应收 · 第 1 行|合同\t\t金额", "应收 · 第 8 行|\tA&B\t137.80")
	expectUnits(t, sample(t, "docx", []byte(`<w:wordDocument xmlns:w="x"><w:p><w:r><w:t>甲</w:t></w:r><w:r><w:t>方</w:t></w:r></w:p></w:wordDocument>`)), "第 1 段|甲方")
	expectUnits(t, sample(t, "doc", []byte(`{\rtf1\ansi\ansicpg936{\fonttbl hidden}\'ba\'cf\'cd\'ac\par\u30002?\u26041?}`)), "第 1 段|合同", "第 2 段|甲方")
}

func TestRejectInvalidAndCancel(t *testing.T) {
	for _, path := range []string{
		sample(t, "txt", []byte("\x00binary")),
		sample(t, "txt", bytes.Repeat([]byte("x"), maxUnit+1)),
		sample(t, "xlsx", []byte("PK\x03\x04broken")),
		sample(t, "xlsx", []byte("<config>secret</config>")),
		sample(t, "xls", []byte(`<Workbook><Worksheet><Row><Cell Index='99999999'/></Row></Worksheet></Workbook>`)),
		zipSample(t, "xlsx", map[string]string{"xl/worksheets/sheet1.xml": `<row><c t="s"><v>3</v></c></row>`}),
		zipSample(t, "docx", map[string]string{"word/document.xml": "<!DOCTYPE p><p/>"}),
		zipSample(t, "docx", map[string]string{"word/document.xml": "<w:p><w:t>wrong</w:p>"}),
		zipSample(t, "docx", map[string]string{"word/document.xml": "<w:p><w:t>incomplete"}),
		zipSample(t, "docx", map[string]string{"word/document.xml": `<p attr="` + strings.Repeat("x", maxUnit) + `"/>`}),
	} {
		if _, err := Extract(path, func(string, string) error { return nil }); err == nil {
			t.Error("accepted invalid file", path)
		}
	}
	stop := errors.New("stop")
	path := zipSample(t, "docx", map[string]string{"word/document.xml": "<doc><p><t>first</t></p><p><t>second</t></p></doc>"})
	calls := 0
	_, err := Extract(path, func(string, string) error { calls++; return stop })
	if err != stop || calls != 1 {
		t.Fatal(err, calls)
	}
}

func BenchmarkExtractXLSX(b *testing.B) {
	const row = `<row><c t="s"><v>0</v></c><c r="C1"><v>1299</v></c><c t="inlineStr"><is><t>合同附件</t></is></c></row>`
	data := "<worksheet>" + strings.Repeat(row, 10000) + "</worksheet>"
	path := zipSample(b, "xlsx", map[string]string{
		"xl/sharedStrings.xml":     "<sst><si><t>深圳</t></si></sst>",
		"xl/worksheets/sheet1.xml": data,
	})
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		n := 0
		_, err := Extract(path, func(string, string) error { n++; return nil })
		if err != nil || n != 10000 {
			b.Fatal(err, n)
		}
	}
}
