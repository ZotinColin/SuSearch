package doc

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func legacyUTF16(s string) []byte {
	var b []byte
	for _, v := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}

func legacyFixture(t *testing.T, name string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func legacyUnits(out *[]string) func(string, string) error {
	return func(location, body string) error {
		*out = append(*out, location+"="+body)
		return nil
	}
}

// Synthetic SIT report with damaged metadata. The unrelated summary
// stream deliberately points outside the compound file.
func sitDocument(sector int, broken, encrypted bool) []byte {
	const free, end = 0xffffffff, 0xfffffffe
	le := binary.LittleEndian
	put16 := func(data []byte, values ...int) {
		for i, v := range values {
			le.PutUint16(data[2*i:], uint16(v))
		}
	}
	put32 := func(data []byte, values ...int) {
		for i, v := range values {
			le.PutUint32(data[4*i:], uint32(v))
		}
	}
	b := make([]byte, sector*3+8192)
	n := 4096 / sector
	copy(b, "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")
	put16(b[24:], 62, 3, 0xfffe, 9, 6)
	if n == 1 {
		put16(b[26:], 4, 0xfffe, 12)
		put32(b[40:], 1)
	}
	put32(b[44:], 1, 1, 0, 4096, end, 0, end, 0)
	for i := 80; i < 512; i += 4 {
		put32(b[i:], free)
	}
	fat := b[sector : sector*2]
	for i := range fat {
		fat[i] = 0xff
	}
	put32(fat, 0xfffffffd, end)
	for _, start := range []int{2, 2 + n} {
		for i := 0; i < n-1; i++ {
			put32(fat[4*(start+i):], start+i+1)
		}
		put32(fat[4*(start+n-1):], end)
	}
	entry := func(i int, name string, start, left, right int) {
		buf := b[sector*2+i*128:]
		text := legacyUTF16(name)
		copy(buf, text)
		put16(buf[64:], len(text)+2, 0x102)
		put32(buf[68:], left, right, free)
		put32(buf[116:], start, 4096)
		if i == 0 {
			buf[66] = 5
			put32(buf[76:], 1)
			put32(buf[120:], 0)
		}
	}
	entry(0, "Root Entry", end, free, free)
	entry(1, "WordDocument", 2, 2, 3)
	entry(2, "1Table", 2+n, free, free)
	entry(3, "\x05SummaryInformation", 98765, free, free)
	word := b[sector*3:]
	put16(word, 0xa5ec, 0xc1)
	put16(word[10:], 0x200)
	if encrypted {
		put16(word[10:], 0x300)
	}
	put32(word[24:], 1024, 2050)
	copy(word[1024:], "SIT ")
	last := 4 + copy(word[1536:], legacyUTF16("测试报告\r签收确认"))/2
	copy(word[2048:], "!\r")
	put32(word[0x4c:], last+2)
	put32(word[0x1a2:], 36, 50)
	clx := word[4096+36:]
	copy(clx, "\x01\x02\x00\x00\x00\x02")
	put32(clx[6:], 40, 0, 4, last, last+2)
	put32(clx[28:], 0x40000800)
	put32(clx[36:], 1536)
	if broken {
		put32(clx[36:], 98765)
	}
	put32(clx[44:], 0x40001000)
	return b
}

func TestLegacySIT(t *testing.T) {
	for _, sector := range []int{512, 4096} {
		data := sitDocument(sector, false, false)
		path := legacyFixture(t, "SIT.docx", data)
		var out []string
		warning, err := legacy(path, "docx", legacyUnits(&out))
		if err != nil || warning != "" || strings.Join(out, "|") != "第 1 段=SIT 测试报告|第 2 段=签收确认!" {
			t.Fatalf("%d: %v %q %v", sector, out, warning, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
			t.Fatal("source modified")
		}
	}
	var out []string
	warning, err := legacy(legacyFixture(t, "SIT.doc", sitDocument(512, true, false)), "doc", legacyUnits(&out))
	if err != nil || !strings.Contains(warning, "不完整") || strings.Join(out, "|") != "第 1 段=SIT|第 2 段=!" {
		t.Fatal(out, warning, err)
	}
	for _, b := range [][]byte{sitDocument(512, false, true), sitDocument(512, false, false)[:5632]} {
		if _, err := legacy(legacyFixture(t, "SIT.doc", b), "doc", legacyUnits(&out)); err == nil {
			t.Fatal("expected error")
		}
	}
}

func TestLegacyBIFF(t *testing.T) {
	var b []byte
	le := binary.LittleEndian
	record := func(kind int, p []byte) {
		b = le.AppendUint16(b, uint16(kind))
		b = le.AppendUint16(b, uint16(len(p)))
		b = append(b, p...)
	}
	record(9, []byte{2, 0, 16, 0})
	record(0x42, []byte{0xa8, 3})
	record(4, []byte{2, 0, 0, 0, 0, 0, 0, 4, 0xc9, 0xee, 0xdb, 0xda})
	record(3, le.AppendUint64([]byte{2, 0, 2, 0, 0, 0, 0}, math.Float64bits(27)))
	record(5, []byte{2, 0, 3, 0, 0, 0, 0, 1, 0})
	record(10, nil)
	var out []string
	if _, err := legacy(legacyFixture(t, "采购.XLS", b), "xls", legacyUnits(&out)); err != nil || strings.Join(out, "") != "Sheet 1 · 第 3 行=深圳\t\t27\tTRUE" {
		t.Fatal(out, err)
	}
	b = nil
	out = nil
	record(0x809, []byte{0, 6, 5, 0})
	bound := len(b) + 4
	record(0x85, append([]byte{0, 0, 0, 0, 0, 0, 2, 1}, legacyUTF16("明细")...))
	record(0xfc, []byte{1, 0, 0, 0, 1, 0, 0, 0, 3, 0, 0, 'A'})
	record(0x3c, append([]byte{1}, legacyUTF16("公司")...))
	record(10, nil)
	le.PutUint32(b[bound:], uint32(len(b)))
	record(0x809, []byte{0, 6, 16, 0})
	record(0xfd, make([]byte, 10))
	record(0x27e, []byte{0, 0, 1, 0, 0, 0, 110, 0, 0, 0})
	record(10, nil)
	if err := readBIFF(b, legacyUnits(&out)); err != nil || strings.Join(out, "") != "明细 · 第 1 行=A公司\t27" {
		t.Fatal(out, err)
	}
}

func TestLegacyPPTLiveSlides(t *testing.T) {
	le := binary.LittleEndian
	record := func(kind, flags int, data []byte) []byte {
		b := le.AppendUint16(nil, uint16(flags))
		b = le.AppendUint16(b, uint16(kind))
		b = le.AppendUint32(b, uint32(len(data)))
		return append(b, data...)
	}
	atom := func(ref, id byte) []byte {
		return record(1011, 0, []byte{ref, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, id, 0, 0, 0})
	}
	slides := append(atom(2, 10), atom(3, 11)...)
	slides = append(slides, record(4000, 0, legacyUTF16("采购清单"))...)
	b := record(1000, 15, append(record(4080, 15, slides), record(4080, 47, atom(4, 12))...))
	offsets := []int{0, len(b)}
	b = append(b, record(1006, 15, nil)...)
	b = append(b, record(1006, 15, record(4008, 0, []byte("deleted")))...)
	offsets = append(offsets, len(b))
	b = append(b, record(1006, 15, record(0xf00d, 0, record(4000, 0, legacyUTF16("数量"))))...)
	offsets = append(offsets, len(b))
	note := append(record(1009, 0, []byte{11, 0, 0, 0}), record(4000, 0, legacyUTF16("请确认"))...)
	b = append(b, record(1008, 15, note)...)
	directory := le.AppendUint32(nil, 4<<20|1)
	for _, off := range offsets {
		directory = le.AppendUint32(directory, uint32(off))
	}
	edit := make([]byte, 28)
	le.PutUint32(edit[12:], uint32(len(b)))
	le.PutUint32(edit[16:], 1)
	b = append(b, record(6002, 0, directory)...)
	latest := len(b)
	b = append(b, record(4085, 0, edit)...)
	var out []string
	w, err := readPPT(b, latest, legacyUnits(&out))
	if w != "" || err != nil || strings.Join(out, "") != "第 2 页=采购清单\n数量\n请确认" {
		t.Fatal(out, w, err)
	}
}
