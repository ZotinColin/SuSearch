package doc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
)

// MS-OXRTFCP sections 2.1.2.1 and 2.1.3.1. Use only as a fallback when
// Outlook did not save a usable plain or HTML representation.
func msgRTF(s io.Reader, emit emitUnit) error {
	var hdr [16]byte
	if _, err := io.ReadFull(s, hdr[:]); err != nil {
		return err
	}
	n, raw := u32(hdr[:])-12, u32(hdr[4:])
	if n < 0 || raw < 0 {
		return errors.New("MSG 富文本长度无效")
	}
	if n > mailBodyLimit || raw > mailBodyLimit {
		return errMailLimit
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(s, data); err != nil {
		return err
	}
	invalid := errors.New("MSG 富文本内容无效")
	switch string(hdr[8:12]) {
	case "MELA":
		if raw != n {
			return invalid
		}
	case "LZFu":
		if ^crc32.Update(^uint32(0), crc32.IEEETable, data) != binary.LittleEndian.Uint32(hdr[12:]) {
			return invalid
		}
		var dict [4096]byte
		pos := copy(dict[:], `{\rtf1\ansi\mac\deff0\deftab720{\fonttbl;}{\f0\fnil \froman \fswiss \fmodern \fscript \fdecor MS Sans SerifSymbolArialTimes New RomanCourier{\colortbl\red0\green0\blue0`+"\r\n"+`\par \pard\plain\f0\fs20\b\i\u\tab\tx`)
		out := make([]byte, 0, raw)
		put := func(b byte) {
			dict[pos] = b
			pos = (pos + 1) % len(dict)
			out = append(out, b)
		}
		for len(data) > 0 && len(out) < raw {
			flags := data[0]
			data = data[1:]
			for i := 0; i < 8 && len(out) < raw; i++ {
				if len(data) == 0 {
					return invalid
				}
				if flags&(1<<i) == 0 {
					put(data[0])
					data = data[1:]
					continue
				}
				if len(data) < 2 {
					return invalid
				}
				ref := int(binary.BigEndian.Uint16(data))
				data = data[2:]
				off, count := ref>>4, (ref&15)+2
				if off == pos || count > raw-len(out) {
					return invalid
				}
				for j := 0; j < count; j++ {
					put(dict[(off+j)%len(dict)])
				}
			}
		}
		if len(out) != raw {
			return invalid
		}
		data = out
	default:
		return invalid
	}
	if !bytes.HasPrefix(data, []byte("{\\rtf")) {
		return invalid
	}
	return rtf(bytes.NewReader(data), func(at, text string) error { return emit("正文 · "+at, text) })
}
