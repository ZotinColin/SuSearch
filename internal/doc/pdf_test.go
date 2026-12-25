package doc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
