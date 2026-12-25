package doc

import (
	"errors"
	"fmt"
	"strings"
)

var errPPT = errors.New("PPT 编辑记录或演示文稿流损坏")

type pptRecord struct {
	kind, version, instance int
	data                    []byte
}

func pptAt(data []byte, offset int) (pptRecord, error) {
	if offset+8 > len(data) {
		return pptRecord{}, errPPT
	}
	h := data[offset:]
	size := u32(h[4:])
	if size > len(h)-8 {
		return pptRecord{}, errPPT
	}
	return pptRecord{u16(h[2:]), u16(h) & 15, u16(h) >> 4, h[8 : 8+size]}, nil
}

func pptWalk(data []byte, depth int, visit func(pptRecord) error) error {
	if depth > 48 {
		return errPPT
	}
	for len(data) > 0 {
		r, err := pptAt(data, 0)
		if err != nil {
			return err
		}
		if err := visit(r); err != nil {
			return err
		}
		// OfficeArtClientTextbox wraps PowerPoint atoms despite version 0.
		// PowerPoint 2007 round-trip records contain opaque ZIP payloads.
		if depth > 0 && (r.version == 15 || r.kind == 0xf00d) && (r.kind < 1053 || r.kind > 1064) {
			if err := pptWalk(r.data, depth+1, visit); err != nil {
				return err
			}
		}
		data = data[8+len(r.data):]
	}
	return nil
}

// PowerPoint fast saves append records, leaving removed slides in the stream.
// Resolve only the live document and its slide/notes references, newest first.
func pptDirectory(data []byte, edit int) (map[int]int, int, error) {
	offsets := map[int]int{}
	docID := 0
	for edit != 0 {
		r, err := pptAt(data, edit)
		if err != nil || r.kind != 4085 || len(r.data) < 20 {
			return nil, 0, errPPT
		}
		if docID == 0 {
			docID = u32(r.data[16:])
		}
		directory, err := pptAt(data, u32(r.data[12:]))
		if err != nil || directory.kind != 6002 {
			return nil, 0, errPPT
		}
		buf := directory.data
		for len(buf) > 0 {
			if len(buf) < 4 {
				return nil, 0, errPPT
			}
			count, id := u32(buf)>>20, u32(buf)&0xfffff
			if count == 0 || 4+count*4 > len(buf) {
				return nil, 0, errPPT
			}
			buf = buf[4:]
			for i := range count {
				if _, ok := offsets[id+i]; !ok {
					offsets[id+i] = u32(buf)
				}
				buf = buf[4:]
			}
		}
		previous := u32(r.data[8:])
		if previous >= edit {
			return nil, 0, errPPT
		}
		edit = previous
	}
	if _, ok := offsets[docID]; !ok {
		return nil, 0, errPPT
	}
	return offsets, docID, nil
}

func (r pptRecord) appendText(s *strings.Builder) error {
	if r.kind != 4000 && r.kind != 4008 {
		return nil
	}
	if len(r.data) > 2<<20 || s.Len() > 4<<20 {
		return errors.New("PPT 单页文字过长")
	}
	var text string
	if r.kind == 4000 {
		text = wideText(r.data)
	} else {
		text = westernText(r.data)
	}
	text = strings.TrimSpace(strings.TrimRight(text, "\x00"))
	if text != "" && text != "*" {
		if s.Len() > 0 {
			s.WriteByte('\n')
		}
		s.WriteString(strings.ReplaceAll(text, "\r", "\n"))
	}
	return nil
}

func readPPT(data []byte, edit int, emit func(string, string) error) (string, error) {
	offsets, docID, err := pptDirectory(data, edit)
	if err != nil {
		return "", err
	}
	lookup := func(id, kind int) (pptRecord, error) {
		offset, ok := offsets[id]
		if !ok {
			return pptRecord{}, errPPT
		}
		rec, err := pptAt(data, offset)
		if err != nil || rec.kind != kind {
			return pptRecord{}, errPPT
		}
		return rec, nil
	}
	document, err := lookup(docID, 1000)
	if err != nil {
		return "", err
	}
	notes := map[int][]byte{}
	var slides []byte
	partial := false
	err = pptWalk(document.data, 0, func(list pptRecord) error {
		if list.kind != 4080 {
			return nil
		}
		switch list.instance {
		case 0:
			slides = list.data
		case 2:
			return pptWalk(list.data, 0, func(entry pptRecord) error {
				if entry.kind != 1011 || len(entry.data) < 4 {
					return nil
				}
				note, err := lookup(u32(entry.data), 1008)
				if err != nil {
					partial = true
					return nil
				}
				atom, err := pptAt(note.data, 0)
				if err != nil || atom.kind != 1009 || len(atom.data) < 4 {
					partial = true
					return nil
				}
				notes[u32(atom.data)] = note.data
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var text strings.Builder
	var page, ref, id int
	flush := func() error {
		if page == 0 {
			return nil
		}
		add := func(r pptRecord) error { return r.appendText(&text) }
		slide, err := lookup(ref, 1006)
		if err != nil || pptWalk(slide.data, 1, add) != nil {
			partial = true
		}
		if pptWalk(notes[id], 1, add) != nil {
			partial = true
		}
		if text.Len() == 0 {
			return nil
		}
		err = emit(fmt.Sprintf("第 %d 页", page), text.String())
		text.Reset()
		return err
	}
	err = pptWalk(slides, 0, func(r pptRecord) error {
		if r.kind == 1011 {
			if len(r.data) < 16 {
				return errPPT
			}
			if err := flush(); err != nil {
				return err
			}
			page++
			ref, id = u32(r.data), u32(r.data[12:])
		} else if page > 0 {
			return r.appendText(&text)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := flush(); err != nil {
		return "", err
	}
	if partial {
		return "PPT 部分幻灯片或备注记录不完整", nil
	}
	return "", nil
}
