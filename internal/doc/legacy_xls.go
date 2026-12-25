package doc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

var errBIFF = errors.New("XLS 工作簿记录损坏或不完整")

// BIFF8 uses zero-extended Unicode for compressed strings. Older BIFF records
// instead encode bytes according to the workbook CODEPAGE.
func biffString(raw []byte, codepage int) string {
	switch codepage {
	case 936:
		text, _ := simplifiedchinese.GBK.NewDecoder().Bytes(raw)
		return string(text)
	case 950:
		text, _ := traditionalchinese.Big5.NewDecoder().Bytes(raw)
		return string(text)
	default:
		return westernText(raw)
	}
}

type biffStream struct {
	data   []byte
	offset int
}

func (r *biffStream) next() (int, []byte, error) {
	b := r.data[r.offset:]
	if len(b) < 4 || 4+u16(b[2:]) > len(b) {
		return 0, nil, errBIFF
	}
	n := 4 + u16(b[2:])
	r.offset += n
	return u16(b), b[4:n], nil
}

// SST may split anywhere between characters. Only a CONTINUE record in the
// character data carries a fresh width flag. Formatting runs have no flag.
type biffStrings struct {
	stream *biffStream
	buf    []byte
}

func (s *biffStrings) more() bool {
	tag, data, err := s.stream.next()
	if err != nil || tag != 0x3c || len(data) == 0 {
		return false
	}
	s.buf = data
	return true
}

func (s *biffStrings) read(n int) ([]byte, error) {
	if n <= len(s.buf) {
		p := s.buf[:n]
		s.buf = s.buf[n:]
		return p, nil
	}
	if n > len(s.stream.data) {
		return nil, errBIFF
	}
	p := make([]byte, n)
	for pos := 0; pos < n; {
		if len(s.buf) == 0 && !s.more() {
			return nil, errBIFF
		}
		taken := copy(p[pos:], s.buf)
		s.buf = s.buf[taken:]
		pos += taken
	}
	return p, nil
}

func (s *biffStrings) text(short bool) (string, error) {
	headerSize := 3
	if short {
		headerSize = 2
	}
	h, err := s.read(headerSize)
	if err != nil {
		return "", err
	}
	count, flags := u16(h), h[headerSize-1]
	if short {
		count = int(h[0])
	}
	extra := 0
	if flags&8 != 0 {
		p, err := s.read(2)
		if err != nil {
			return "", err
		}
		extra += 4 * u16(p)
	}
	if flags&4 != 0 {
		p, err := s.read(4)
		if err != nil {
			return "", err
		}
		extra += u32(p)
	}
	chars := make([]uint16, count)
	for i := range chars {
		if len(s.buf) == 0 {
			if !s.more() {
				return "", errBIFF
			}
			flags, s.buf = s.buf[0], s.buf[1:]
		}
		width := 1 + int(flags&1)
		if len(s.buf) < width {
			return "", errBIFF
		}
		if width == 2 {
			chars[i] = uint16(u16(s.buf))
		} else {
			chars[i] = uint16(s.buf[0])
		}
		s.buf = s.buf[width:]
	}
	if _, err := s.read(extra); err != nil {
		return "", err
	}
	return string(utf16.Decode(chars)), nil
}

func biffRK(data []byte) float64 {
	raw := u32(data)
	x := float64(int32(raw) >> 2)
	if raw&2 == 0 {
		x = math.Float64frombits(uint64(raw&^3) << 32)
	}
	if raw&1 != 0 {
		x /= 100
	}
	return x
}

func biffBool(v, kind byte) string {
	if kind != 0 {
		msg := map[byte]string{0: "#NULL!", 7: "#DIV/0!", 15: "#VALUE!", 23: "#REF!", 29: "#NAME?", 36: "#NUM!", 42: "#N/A"}[v]
		if msg != "" {
			return msg
		}
		return "#ERROR"
	}
	if v == 0 {
		return "FALSE"
	}
	return "TRUE"
}

// Consume rows in sheet order. Only the SST and the current row stay live.
func readBIFF(data []byte, emit func(string, string) error) error {
	r := biffStream{data: data}
	sheets := map[int]string{}
	codepage := 1252
	var shared []string
	var formats []int
	custom := map[int]string{}
	var biff8, dates1904, worksheet bool
	var name string
	var cells []string
	row, sheetCount := -1, 0
	flush := func() error {
		if len(cells) == 0 {
			return nil
		}
		text := strings.Join(cells, "\t")
		cells = cells[:0]
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return emit(fmt.Sprintf("%s · 第 %d 行", name, row+1), text)
	}
	add := func(y, x int, text string) error {
		if x >= 256 {
			return errBIFF
		}
		if y != row {
			if err := flush(); err != nil {
				return err
			}
			row = y
		}
		for len(cells) <= x {
			cells = append(cells, "")
		}
		cells[x] = strings.ReplaceAll(text, "\t", " ")
		return nil
	}
	number := func(value float64, xf int) string {
		raw := strconv.FormatFloat(value, 'f', -1, 64)
		if xf >= len(formats) {
			return raw
		}
		id := formats[xf]
		return excelDisplay(raw, excelFormat(id, custom[id]), dates1904)
	}
	for r.offset < len(data) {
		offset := r.offset
		tag, b, err := r.next()
		if err != nil {
			return err
		}
		switch tag {
		case 0x9, 0x209, 0x409, 0x809: // BOF
			if len(b) < 4 {
				return errBIFF
			}
			biff8 = tag == 0x809 && u16(b) >= 0x600
			worksheet = u16(b[2:]) == 0x10
			if worksheet {
				sheetCount++
				name = sheets[offset]
				if name == "" {
					name = fmt.Sprintf("Sheet %d", sheetCount)
				}
			}
			continue
		case 0xa: // EOF
			if err := flush(); err != nil {
				return err
			}
			worksheet = false
			if len(sheets) == 0 || sheetCount >= len(sheets) {
				return nil
			}
			continue
		case 0x2f:
			return errOfficeLocked
		case 0x42:
			if len(b) >= 2 {
				codepage = u16(b)
			}
		case 0x22:
			if len(b) >= 2 {
				dates1904 = u16(b) != 0
			}
		case 0xe0:
			if len(b) >= 4 {
				formats = append(formats, u16(b[2:]))
			}
		case 0x41e: // FORMAT
			if biff8 && len(b) >= 5 {
				s := biffStrings{&r, b[2:]}
				custom[u16(b)], err = s.text(false)
				if err != nil {
					return err
				}
			}
		case 0x85: // BoundSheet8
			if len(b) < 7 {
				return errBIFF
			}
			if b[5] != 0 {
				continue
			} // chart or macro sheet
			if biff8 {
				s := biffStrings{&r, b[6:]}
				sheets[u32(b)], err = s.text(true)
				if err != nil {
					return err
				}
			} else {
				n := 7 + int(b[6])
				if n > len(b) {
					return errBIFF
				}
				sheets[u32(b)] = biffString(b[7:n], codepage)
			}
		case 0xfc: // SST
			if len(b) < 8 || u32(b[4:]) > 1<<20 {
				return errors.New("XLS 共享字符串表损坏或超过 1048576 项")
			}
			shared = make([]string, u32(b[4:]))
			s := biffStrings{&r, b[8:]}
			for i := range shared {
				shared[i], err = s.text(false)
				if err != nil {
					return err
				}
			}
		}
		if !worksheet || len(b) < 6 {
			continue
		}
		y, x, xf := u16(b), u16(b[2:]), u16(b[4:])
		var value string
		switch tag {
		case 0xfd: // LABELSST
			if len(b) < 10 || u32(b[6:]) >= len(shared) {
				return errBIFF
			}
			value = shared[u32(b[6:])]
		case 4, 0x204, 0xd6: // LABEL, RSTRING
			if len(b) < 8 {
				return errBIFF
			}
			if biff8 {
				s := biffStrings{&r, b[6:]}
				value, err = s.text(false)
				if err != nil {
					return err
				}
			} else {
				n := u16(b[6:])
				if tag == 4 {
					n = int(b[7])
				}
				if n > len(b)-8 {
					return errBIFF
				}
				value = biffString(b[8:8+n], codepage)
			}
		case 2: // INTEGER
			if len(b) < 9 {
				return errBIFF
			}
			value = strconv.Itoa(u16(b[7:]))
		case 3, 0x203: // NUMBER
			pos := 6
			if tag == 3 {
				pos++
			}
			if len(b) < pos+8 {
				return errBIFF
			}
			value = number(math.Float64frombits(binary.LittleEndian.Uint64(b[pos:])), xf)
		case 5, 0x205:
			pos := 6
			if tag == 5 {
				pos++
			}
			if len(b) < pos+2 {
				return errBIFF
			}
			value = biffBool(b[pos], b[pos+1])
		case 0x27e:
			if len(b) < 10 {
				return errBIFF
			}
			value = number(biffRK(b[6:]), xf)
		case 0xbd: // MULRK
			for pos := 4; pos+6 <= len(b)-2; pos += 6 {
				if err := add(y, x, number(biffRK(b[pos+2:]), u16(b[pos:]))); err != nil {
					return err
				}
				x++
			}
			continue
		case 6, 0x206, 0x406: // FORMULA cached result
			if len(b) < 14 {
				return errBIFF
			}
			if u16(b[12:]) != 0xffff {
				value = number(math.Float64frombits(binary.LittleEndian.Uint64(b[6:])), xf)
			} else if b[6] == 1 || b[6] == 2 {
				value = biffBool(b[8], b[6]-1)
			} else if b[6] == 0 && r.offset+4 <= len(data) && u16(data[r.offset:]) == 0x207 {
				_, str, err := r.next()
				if err != nil {
					return err
				}
				if biff8 {
					s := biffStrings{&r, str}
					value, err = s.text(false)
					if err != nil {
						return err
					}
				} else if len(str) >= 2 {
					value = biffString(str[2:], codepage)
				}
			} else {
				continue
			}
		default:
			continue
		}
		if err := add(y, x, value); err != nil {
			return err
		}
	}
	return errBIFF
}
