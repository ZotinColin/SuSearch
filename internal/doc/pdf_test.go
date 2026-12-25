package doc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
)

// Each page except the last one contains text. A flat /Kids array is common
// in office exports and exposes repeated page lookup costs.
func pdfFixture(t testing.TB, pages int, nested bool) string {
	t.Helper()
	const text = "BT /F1 14 Tf 36 740 Td (Report 001-AB/25) Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	parent := 2
	if nested {
		objects = append(objects, "")
		parent = len(objects)
		objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count %d >>", parent, pages)
	}
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objects)+1)
		body := "/Contents 3 0 R /Resources << /Font << /F1 4 0 R >> >>"
		if i == pages-1 {
			body = ""
		}
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 612 792] %s >>", parent, body))
	}
	objects[parent-1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	return writePDF(t, objects)
}

func writePDF(t testing.TB, objects []string) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	var offsets []int
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF", len(objects)+1, start)
	path := filepath.Join(t.TempDir(), "示例.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPDFTextAndBlankPage(t *testing.T) {
	var out []string
	w, err := pdf(pdfFixture(t, 2, false), legacyUnits(&out))
	if err != nil || !strings.Contains(w, "1 页无可提取文字") || strings.Join(out, "") != "第 1 页=Report 001-AB/25" {
		t.Fatal(out, w, err)
	}
}

func TestPDFNestedPages(t *testing.T) {
	var out []string
	w, err := pdf(pdfFixture(t, 4, true), legacyUnits(&out))
	if err != nil || !strings.Contains(w, "1 页无可提取文字") || len(out) != 3 || out[2] != "第 3 页=Report 001-AB/25" {
		t.Fatal(out, w, err)
	}
}

func BenchmarkPDFPages(b *testing.B) {
	path := pdfFixture(b, 200, false)
	for b.Loop() {
		lines := 0
		_, err := pdf(path, func(string, string) error { lines++; return nil })
		if err != nil || lines != 199 {
			b.Fatal(lines, err)
		}
	}
}

func pdfTestStream(s string) string {
	return fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s)
}

// The same title combines ordinary Latin text with a separate embedded font.
// Additional objects (e.g. the CMap) start at reference 7.
func mixedPDF(t *testing.T, font, content string, extra ...string) string {
	t.Helper()
	return writePDF(t, append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /Latin 5 0 R /Han 6 0 R >> >> >>",
		pdfTestStream("BT /Latin 14 Tf (AI-Ready ) Tj /Han 14 Tf " + content + " ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font " + font + " >>",
	}, extra...))
}

func TestPDFChineseFonts(t *testing.T) {
	const identity = "/Subtype /Type0 /Encoding /Identity-H"
	cmap := pdfTestStream(`/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
1 begincodespacerange <0000> <FFFF> endcodespacerange
2 beginbfchar <DFB0> <4E2D> <FAC9> <6587> endbfchar
2 beginbfrange <00FF> <0100> [<6D4B> <8BD5>] <0200> <0201> <4E00> endbfrange
endcmap
CMapName currentdict /CMap defineresource pop end end`)
	for _, tc := range []struct {
		name, font, content, want string
		extra                     []string
	}{
		{"identity", identity + " /ToUnicode 7 0 R", "[<DFB0> -30 <FAC9> <00FF0100> <02000201>] TJ", "中文测试一丁", []string{cmap}},
		{"full-range", identity + " /ToUnicode 7 0 R", "<4E2D6587> Tj", "中文", []string{pdfTestStream("1 beginbfrange <0000> <FFFF> <0000> endbfrange")}},
		{"vertical", "/Subtype /Type0 /Encoding /Identity-V /ToUnicode 7 0 R", "<DFB0FAC9> Tj", "中文", []string{cmap}},
		{"winansi", "/Subtype /TrueType /Encoding /WinAnsiEncoding /ToUnicode 7 0 R", "<DFB0> Tj (ABC) Tj", "中文ABC", []string{pdfTestStream("2 beginbfchar <DF> <4E2D> <B0> <6587> endbfchar")}},
		{"actual-text", identity, "/Span << /ActualText <FEFF4E2D6587> >> BDC <DFB0FAC9> Tj EMC", "中文", nil},
		{"gbk", "/Subtype /Type0 /Encoding /GBK-EUC-H", "<D6D0CEC4> Tj", "中文", nil},
		{"big5", "/Subtype /Type0 /Encoding /ETen-B5-H", "<A4A4A4E5> Tj", "中文", nil},
		{"ucs2", "/Subtype /Type0 /Encoding /UniGB-UCS2-H", "<4E2D6587> Tj", "中文", nil},
		{"adobe-gb1", identity + " /DescendantFonts [<< /Subtype /CIDFontType0 /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) >> >>]", "<11CF0ED3> Tj", "中文", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out []string
			warning, err := pdf(mixedPDF(t, tc.font, tc.content, tc.extra...), legacyUnits(&out))
			if err != nil || warning != "" || strings.Join(out, "") != "第 1 页=AI-Ready "+tc.want {
				t.Fatal(out, warning, err)
			}
		})
	}
}

func TestPDFUnknownGlyphs(t *testing.T) {
	for _, mapping := range []string{"", " /ToUnicode 7 0 R"} {
		path := mixedPDF(t, "/Subtype /Type0 /Encoding /Identity-H"+mapping, "<DFB0FAC9> Tj", pdfTestStream("broken cmap"))
		var out []string
		warning, err := pdf(path, legacyUnits(&out))
		if err != nil || !strings.Contains(warning, "字体映射") || strings.Join(out, "") != "第 1 页=AI-Ready" {
			t.Fatal(out, warning, err)
		}
	}
}

func TestPDFIncompleteCMap(t *testing.T) {
	cmap := pdfTestStream("2 beginbfchar <DFB0> <4E2D> <FAC9> <6587> endbfchar")
	path := mixedPDF(t, "/Subtype /Type0 /Encoding /Identity-H /ToUnicode 7 0 R", "<DFB00000FAC9> Tj", cmap)
	var out []string
	warning, err := pdf(path, legacyUnits(&out))
	if err != nil || !strings.Contains(warning, "字体映射") || strings.Join(out, "") != "第 1 页=AI-Ready 中 文" {
		t.Fatal(out, warning, err)
	}
}

func TestPDFEmbeddedTrueType(t *testing.T) {
	font, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	id, err := font.GlyphIndex(nil, 'Z')
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	const desc = "/Subtype /Type0 /Encoding /Identity-H /DescendantFonts [<< /Subtype /CIDFontType2 /CIDToGIDMap 7 0 R /FontDescriptor << /FontFile2 8 0 R >> >>]"
	gids := []byte{0, 0, byte(id >> 8), byte(id)}
	path := mixedPDF(t, desc, "<0001> Tj", pdfTestStream(string(gids)), pdfTestStream(string(goregular.TTF)))
	var out []string
	warning, err := pdf(path, legacyUnits(&out))
	if err != nil || warning != "" || strings.Join(out, "") != "第 1 页=AI-Ready Z" {
		t.Fatal(out, warning, err)
	}
}
