package doc

import (
	"encoding/binary"
	"io"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	pdfreader "github.com/ledongthuc/pdf"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

type pdfDecoder func(string) string

func pdfUTF16(s string) string {
	chars := make([]uint16, len(s)/2)
	for i := range chars {
		chars[i] = uint16(s[2*i])<<8 | uint16(s[2*i+1])
	}
	text := strings.TrimPrefix(string(utf16.Decode(chars)), "\ufeff")
	if len(s)%2 != 0 {
		text += "\ufffd"
	}
	return text
}

// A leading bit distinguishes byte strings such as <23> and <0023>.
func pdfCode(raw string) uint64 {
	code := uint64(1)
	for i := 0; i < len(raw); i++ {
		code = code<<8 | uint64(raw[i])
	}
	return code
}

type pdfCodeRange struct {
	lo, hi uint64
	base   string
}

func (r pdfCodeRange) text(code uint64) string {
	delta := code - r.lo
	dst := []byte(r.base)
	for i := len(dst) - 1; i >= 0 && delta != 0; i-- {
		delta += uint64(dst[i])
		dst[i] = byte(delta)
		delta >>= 8
	}
	if delta != 0 {
		return "\ufffd"
	}
	return pdfUTF16(string(dst))
}

// ToUnicode maps character codes independently of /Encoding. Keep sequential
// bfranges compact: a single range may cover the entire 16-bit code space.
func pdfToUnicode(font, stream pdfreader.Value, width int) (decode pdfDecoder) {
	defer func() {
		if recover() != nil {
			decode = nil
		}
	}()
	table := map[uint64]string{}
	var ranges, spaces []pdfCodeRange
	pdfreader.Interpret(stream, func(stk *pdfreader.Stack, op string) {
		switch op {
		case "findresource":
			stk.Pop()
			stk.Pop()
			stk.Push(font) // dictionary for the surrounding CIDInit begin/end
		case "begincodespacerange", "beginbfchar", "beginbfrange":
			for stk.Len() > 0 {
				stk.Pop()
			}
		case "endcodespacerange", "endbfchar", "endbfrange":
			arity := 2
			if op == "endbfrange" {
				arity = 3
			}
			for stk.Len() >= arity && len(table)+len(ranges) < 65536 {
				var dst pdfreader.Value
				if op != "endcodespacerange" {
					dst = stk.Pop()
				}
				hi := stk.Pop().RawString()
				lo := hi
				if op != "endbfchar" {
					lo = stk.Pop().RawString()
				}
				if len(lo) == 0 || len(lo) > 4 || len(lo) != len(hi) || lo > hi {
					continue
				}
				a, b := pdfCode(lo), pdfCode(hi)
				switch {
				case op == "endcodespacerange":
					if len(spaces) < 64 {
						spaces = append(spaces, pdfCodeRange{a, b, ""})
					}
				case dst.Kind() == pdfreader.Array:
					for i := 0; i < dst.Len() && a+uint64(i) <= b && len(table) < 65536; i++ {
						if str := dst.Index(i).RawString(); len(str) > 0 && len(str) <= 128 {
							table[a+uint64(i)] = pdfUTF16(str)
						}
					}
				case len(dst.RawString()) > 0 && len(dst.RawString()) <= 128:
					if a == b {
						table[a] = pdfUTF16(dst.RawString())
					} else {
						ranges = append(ranges, pdfCodeRange{a, b, dst.RawString()})
					}
				}
			}
		}
	})
	if len(table)+len(ranges) == 0 {
		return nil
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].lo < ranges[j].lo })
	latin := font.Key("Encoding").Name()
	ascii := width == 1 && (latin == "WinAnsiEncoding" || latin == "StandardEncoding" || latin == "MacRomanEncoding")
	return func(raw string) string {
		var output strings.Builder
		for len(raw) > 0 && output.Len() <= 4*maxUnit {
			length := min(len(raw), width)
			var text string
			for n := 1; n <= min(4, len(raw)); n++ {
				code := pdfCode(raw[:n])
				text = table[code]
				if text == "" && len(ranges) > 0 {
					j := sort.Search(len(ranges), func(i int) bool { return ranges[i].lo > code }) - 1
					if j >= 0 && code <= ranges[j].hi {
						text = ranges[j].text(code)
					}
				}
				if text != "" {
					length = n
					break
				}
				for _, r := range spaces {
					if code >= r.lo && code <= r.hi {
						length = n
						break
					}
				}
			}
			if text == "" {
				text = "\ufffd"
				if ascii && length == 1 && raw[0] >= 32 && raw[0] < 127 {
					text = raw[:1]
				}
			}
			output.WriteString(text)
			raw = raw[length:]
		}
		return output.String()
	}
}

func pdfFontStream(stream pdfreader.Value, limit int) []byte {
	if stream.Kind() != pdfreader.Stream {
		return nil
	}
	r := stream.Reader()
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil || len(b) > limit {
		return nil
	}
	return b
}

// Only Identity-H/V establishes code == CID. A CIDFontType2 may then map
// CIDs through a separate big-endian CIDToGIDMap before the font's own cmap.
func pdfTrueType(desc pdfreader.Value) func(int) rune {
	if desc.Key("Subtype").Name() != "CIDFontType2" {
		return nil
	}
	cidMap := desc.Key("CIDToGIDMap")
	var gids []byte
	if !cidMap.IsNull() && cidMap.Name() != "Identity" {
		gids = pdfFontStream(cidMap, 2<<16)
		if len(gids) == 0 {
			return nil
		}
	}
	data := pdfFontStream(desc.Key("FontDescriptor").Key("FontFile2"), 16<<20)
	if len(data) == 0 {
		return nil
	}
	font, err := sfnt.Parse(data)
	if err != nil {
		return nil
	}
	reverse := make([]rune, font.NumGlyphs())
	var buf sfnt.Buffer
	for ch := rune(0x20); ch <= 0xffff; ch++ {
		if !utf8.ValidRune(ch) || (ch >= 0xe000 && ch <= 0xf8ff) {
			continue
		}
		id, err := font.GlyphIndex(&buf, ch)
		if err != nil || id == 0 || int(id) >= len(reverse) {
			continue
		}
		if reverse[id] != 0 {
			reverse[id] = utf8.RuneError
		} else {
			reverse[id] = ch
		}
	}
	return func(cid int) rune {
		if gids != nil {
			if 2*cid+2 > len(gids) {
				return utf8.RuneError
			}
			cid = int(binary.BigEndian.Uint16(gids[2*cid:]))
		}
		if cid >= len(reverse) || reverse[cid] == 0 {
			return utf8.RuneError
		}
		return reverse[cid]
	}
}

// Adobe GB-EUC-H maps the two GB2312 Hanzi levels to consecutive Adobe-GB1
// CIDs, omitting the last five positions of row D7. Other CIDs are not GBK.
func pdfGB1(cid int) rune {
	switch {
	case cid >= 1 && cid <= 95:
		return rune(cid + 31)
	case cid >= 940 && cid <= 7702:
		i := cid - 940
		if cid >= 4695 {
			i += 5
		}
		s, _ := simplifiedchinese.GBK.NewDecoder().Bytes([]byte{byte(0xb0 + i/94), byte(0xa1 + i%94)})
		ch, _ := utf8.DecodeRune(s)
		return ch
	}
	return utf8.RuneError
}

func pdfIdentity(desc pdfreader.Value) pdfDecoder {
	info := desc.Key("CIDSystemInfo")
	lookup := pdfGB1
	if info.Key("Registry").Text() != "Adobe" || info.Key("Ordering").Text() != "GB1" {
		lookup = pdfTrueType(desc)
	}
	if lookup == nil {
		return nil
	}
	return func(raw string) string {
		var out strings.Builder
		for len(raw) >= 2 {
			out.WriteRune(lookup(int(raw[0])<<8 | int(raw[1])))
			raw = raw[2:]
		}
		if len(raw) != 0 {
			out.WriteRune(utf8.RuneError)
		}
		return out.String()
	}
}

func pdfFont(v pdfreader.Value) (decode pdfDecoder) {
	defer func() {
		if recover() != nil {
			decode = nil
		}
	}()
	if v.IsNull() {
		return nil
	}
	enc := v.Key("Encoding")
	name := enc.Name()
	if enc.Kind() == pdfreader.Stream {
		name = enc.Key("CMapName").Name()
	}
	composite := v.Key("Subtype").Name() == "Type0" || strings.HasPrefix(name, "Identity-")
	if cmap := v.Key("ToUnicode"); cmap.Kind() == pdfreader.Stream {
		width := 1
		if composite {
			width = 2
		}
		if d := pdfToUnicode(v, cmap, width); d != nil {
			return d
		}
	}
	switch strings.TrimSuffix(strings.TrimSuffix(name, "-H"), "-V") {
	case "Identity":
		return pdfIdentity(v.Key("DescendantFonts").Index(0))
	case "UniGB-UCS2", "UniGB-UTF16", "UniCNS-UCS2", "UniCNS-UTF16", "UniJIS-UCS2", "UniJIS-UTF16", "UniKS-UCS2", "UniKS-UTF16":
		return pdfUTF16
	case "UniGB-UTF8", "UniCNS-UTF8":
		return func(s string) string { return strings.ToValidUTF8(s, "\ufffd") }
	case "GBK-EUC", "GBKp-EUC", "GB-EUC", "GBpc-EUC", "GBK2K":
		return func(s string) string { out, _ := simplifiedchinese.GB18030.NewDecoder().String(s); return out }
	case "B5", "B5pc", "ETen-B5", "ETenms-B5", "HKscs-B5":
		return func(s string) string { out, _ := traditionalchinese.Big5.NewDecoder().String(s); return out }
	}
	if composite {
		return nil
	}
	font := pdfreader.Font{V: v}
	return font.Encoder().Decode
}
