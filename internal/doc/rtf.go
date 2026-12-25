package doc

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func rtfLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

func rtfControl(r *bufio.Reader, first byte) (string, int, error) {
	var control []byte
	control = append(control, first)
	b, err := r.ReadByte()
	for err == nil && rtfLetter(b) && len(control) < 64 {
		control = append(control, b)
		b, err = r.ReadByte()
	}
	var arg []byte
	if b == '-' {
		arg = append(arg, b)
		b, err = r.ReadByte()
	}
	for err == nil && b >= '0' && b <= '9' && len(arg) < 12 {
		arg = append(arg, b)
		b, err = r.ReadByte()
	}
	if err != nil {
		return "", 0, err
	}
	if b != ' ' {
		r.UnreadByte()
	}
	v, _ := strconv.Atoi(string(arg))
	return string(control), v, nil
}

// Some Office exporters save RTF with a .doc suffix. Read paragraph text
// only, skipping embedded images, objects and non-rendered destinations.
func rtf(src io.Reader, emit emitUnit) error {
	r := bufio.NewReader(src)
	type group struct {
		skip     bool
		uc       int
		codepage encoding.Encoding
	}
	cur := group{uc: 1, codepage: charmap.Windows1252}
	var stack []group
	var text strings.Builder
	var raw bytes.Buffer
	var high rune
	var number, skip int
	flush := func() error {
		if raw.Len() == 0 {
			return nil
		}
		value, err := cur.codepage.NewDecoder().Bytes(raw.Bytes())
		if err != nil {
			return err
		}
		text.Write(value)
		raw.Reset()
		return nil
	}
	paragraph := func() error {
		if err := flush(); err != nil {
			return err
		}
		number++
		err := emit("第 "+strconv.Itoa(number)+" 段", strings.TrimSpace(text.String()))
		text.Reset()
		return err
	}
	for {
		b, err := r.ReadByte()
		if err != nil {
			return errors.New("RTF 文档不完整")
		}
		if text.Len()+raw.Len() > 4*maxUnit {
			return errUnitLimit
		}
		switch b {
		case '{':
			if len(stack) >= 128 {
				return errors.New("RTF 嵌套过深")
			}
			stack = append(stack, cur)
		case '}':
			if err := flush(); err != nil {
				return err
			}
			if len(stack) <= 1 {
				return paragraph()
			}
			cur = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
		case '\r', '\n':
		case '\\':
			b, err = r.ReadByte()
			if err != nil {
				return err
			}
			if b == '*' {
				cur.skip = true
				continue
			}
			if !rtfLetter(b) {
				switch b {
				case '\'':
					var pair [2]byte
					if _, err := io.ReadFull(r, pair[:]); err != nil {
						return err
					}
					hex, err := strconv.ParseUint(string(pair[:]), 16, 8)
					if err != nil {
						return errors.New("RTF 字符编码无效")
					}
					b = byte(hex)
				case '~':
					b = ' '
				case '{', '}', '\\':
				default:
					continue
				}
				if skip > 0 {
					skip--
				} else if !cur.skip {
					raw.WriteByte(b)
				}
				continue
			}
			word, arg, err := rtfControl(r, b)
			if err != nil {
				return err
			}
			if word == "bin" {
				if arg < 0 {
					return errors.New("RTF 数据长度无效")
				}
				if _, err := io.CopyN(io.Discard, r, int64(arg)); err != nil {
					return err
				}
				continue
			}
			if cur.skip {
				continue
			}
			switch word {
			case "fonttbl", "colortbl", "stylesheet", "info", "pict", "object", "fldinst", "datastore", "listtable", "listoverridetable":
				cur.skip = true
			case "ansicpg":
				switch arg {
				case 936, 54936:
					cur.codepage = simplifiedchinese.GB18030
				case 1252:
					cur.codepage = charmap.Windows1252
				}
			case "uc":
				cur.uc = arg
			case "u":
				if err := flush(); err != nil {
					return err
				}
				skip = cur.uc
				c := rune(uint16(arg))
				if c >= 0xd800 && c <= 0xdbff {
					high = c
					continue
				}
				if high != 0 {
					c = utf16.DecodeRune(high, c)
					high = 0
				}
				text.WriteRune(c)
			case "par", "row":
				if err := paragraph(); err != nil {
					return err
				}
			case "tab", "cell":
				raw.WriteByte('\t')
			case "line":
				raw.WriteByte('\n')
			}
		default:
			if skip > 0 {
				skip--
			} else if !cur.skip {
				raw.WriteByte(b)
			}
		}
	}
}
