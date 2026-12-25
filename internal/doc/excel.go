package doc

import (
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Excel reuses a string table across sheets. Cache the first few MiB and
// retain only end offsets for overflow, plus a read-ahead window for nearby
// references. A sequential sheet then needs few random reads.
type sharedStrings struct {
	cache   []string
	memory  int
	file    *os.File
	out     *bufio.Writer
	offsets []uint32
	window  []byte
	start   int64
}

func (ss *sharedStrings) close() {
	if ss.file != nil {
		ss.file.Close()
		ss.file = nil
	}
}

func (ss *sharedStrings) add(value string) error {
	ss.memory += len(value) + 24
	if ss.memory <= 8<<20 {
		ss.cache = append(ss.cache, value)
		return nil
	}
	if ss.file == nil {
		f, err := newStringSpill()
		if err != nil {
			return err
		}
		ss.file = f
		ss.out = bufio.NewWriterSize(f, 64<<10)
		ss.offsets = []uint32{0}
	}
	if len(ss.offsets) > 4<<20 {
		return errors.New("Excel 共享字符串数量超过限制")
	}
	if _, err := ss.out.WriteString(value); err != nil {
		return err
	}
	ss.offsets = append(ss.offsets, ss.offsets[len(ss.offsets)-1]+uint32(len(value)))
	return nil
}

func (ss *sharedStrings) load(s *xmlStream) error {
	for {
		t, err := s.next()
		if err == io.EOF {
			if ss.out != nil {
				return ss.out.Flush()
			}
			return nil
		}
		if err != nil {
			return err
		}
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "si" {
			value, err := s.rich(s.depth)
			if err != nil {
				return err
			}
			if err = ss.add(value); err != nil {
				return err
			}
		}
	}
}

func (ss *sharedStrings) lookup(v string) (string, error) {
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 || i >= len(ss.cache)+max(0, len(ss.offsets)-1) {
		return "", errors.New("Excel 共享字符串引用无效")
	}
	if i < len(ss.cache) {
		return ss.cache[i], nil
	}
	i -= len(ss.cache)
	start, end := int64(ss.offsets[i]), int64(ss.offsets[i+1])
	if start == end {
		return "", nil
	}
	if start < ss.start || end > ss.start+int64(len(ss.window)) {
		if cap(ss.window) < int(end-start) {
			ss.window = make([]byte, max(64<<10, int(end-start)))
		}
		n, err := ss.file.ReadAt(ss.window[:cap(ss.window)], start)
		if err != nil && (err != io.EOF || int64(n) < end-start) {
			return "", err
		}
		ss.window = ss.window[:n]
		ss.start = start
	}
	return string(ss.window[start-ss.start : end-ss.start]), nil
}

var formatLiteral = regexp.MustCompile(`"[^"]*"|\[[^\]]*\]|\\.`)

func excelFormat(id int, code string) string {
	switch id {
	case 22:
		return "datetime"
	case 18, 19, 20, 21, 32, 33, 45, 47:
		return "time"
	case 46:
		return "elapsed"
	}
	if id >= 14 && id <= 17 || id >= 27 && id <= 36 || id >= 50 && id <= 58 {
		return "date"
	}
	code, _, _ = strings.Cut(code, ";")
	if len(code) >= 2 && len(code) <= 32 && strings.Trim(code, "0") == "" {
		return code
	}
	code = strings.ToLower(code)
	if strings.Contains(code, "[h]") {
		return "elapsed"
	}
	code = formatLiteral.ReplaceAllString(code, "")
	clock := strings.ContainsAny(code, "hs")
	if strings.ContainsAny(code, "yd") {
		if clock {
			return "datetime"
		}
		return "date"
	}
	if clock {
		return "time"
	}
	return ""
}

func excelDisplay(value, format string, date1904 bool) string {
	if format == "" {
		return value
	}
	if format[0] == '0' {
		if len(value) < len(format) && strings.Trim(value, "0123456789") == "" {
			return format[len(value):] + value
		}
		return value
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(v) || v < 0 || v > 2958465.99999 {
		return value
	}
	seconds := int(math.Round(v * 86400))
	days := seconds / 86400
	hours := seconds / 3600
	if format != "elapsed" {
		hours %= 24
	}
	clock := fmt.Sprintf("%02d:%02d:%02d", hours, (seconds/60)%60, seconds%60)
	if format == "time" || format == "elapsed" {
		return clock
	}
	var date string
	switch {
	case date1904:
		date = time.Date(1904, 1, 1+days, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	case days == 60:
		date = "1900-02-29" // Excel's historical leap-year compatibility
	default:
		if days > 60 {
			days--
		}
		date = time.Date(1899, 12, 31+days, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	if format == "datetime" {
		date += " " + clock
	}
	return date
}

type workbook struct {
	shared   sharedStrings
	styles   []string
	date1904 bool
}

func (w *workbook) stylesXML(s *xmlStream) error {
	custom := map[int]string{}
	inXfs := false
	for {
		t, err := s.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "numFmt":
				id := intAttr(e, "numFmtId", 0)
				custom[id] = excelFormat(id, attr(e, "formatCode"))
			case "cellXfs":
				inXfs = true
			case "xf":
				if inXfs {
					id := intAttr(e, "numFmtId", 0)
					format, ok := custom[id]
					if !ok {
						format = excelFormat(id, "")
					}
					w.styles = append(w.styles, format)
				}
			}
			if len(w.styles) > 65536 || len(custom) > 65536 {
				return errors.New("Excel 样式过多")
			}
		case xml.EndElement:
			if e.Name.Local == "cellXfs" {
				inXfs = false
			}
		}
	}
}

func (w *workbook) cell(s *xmlStream, c xml.StartElement) (string, error) {
	var value, formula strings.Builder
	var inline, field string
	depth := s.depth
	for s.depth >= depth {
		t, err := s.next()
		if err != nil {
			return "", err
		}
		switch e := t.(type) {
		case xml.StartElement:
			field = e.Name.Local
			if field == "is" {
				inline, err = s.rich(s.depth)
				if err != nil {
					return "", err
				}
			}
		case xml.CharData:
			switch field {
			case "v":
				value.Write(e)
			case "f":
				formula.Write(e)
			}
			if value.Len()+formula.Len() > 4*maxUnit {
				return "", errUnitLimit
			}
		case xml.EndElement:
			field = ""
		}
	}
	if inline != "" {
		return inline, nil
	}
	v := value.String()
	if v == "" {
		if formula.Len() > 0 {
			return "=" + formula.String(), nil
		}
		return "", nil
	}
	switch attr(c, "t") {
	case "s":
		return w.shared.lookup(v)
	case "b":
		if v == "1" {
			return "TRUE", nil
		}
		return "FALSE", nil
	case "", "n":
		i := intAttr(c, "s", 0)
		if i >= 0 && i < len(w.styles) {
			return excelDisplay(v, w.styles[i], w.date1904), nil
		}
	}
	return v, nil
}

func column(ref string) int {
	i, col := 0, 0
	for i < len(ref) {
		c := ref[i] &^ 32
		if c < 'A' || c > 'Z' {
			break
		}
		col = col*26 + int(c-'A'+1)
		i++
	}
	if i == 0 || i > 3 || i == len(ref) || strings.Trim(ref[i:], "0123456789") != "" {
		return -1
	}
	return col
}

// Table rows retain empty columns so a tab index maps to the original cell.
type tableRow struct {
	cells []string
	size  int
}

func (r *tableRow) put(col, span int, v string) error {
	if col < 1 || col > 16384 || span < 1 || span > 16385-col {
		return errors.New("表格列号越界")
	}
	for len(r.cells) < col+span-1 {
		r.cells = append(r.cells, "")
	}
	r.size += len(v) - len(r.cells[col-1])
	if r.size > 4*maxUnit {
		return errUnitLimit
	}
	r.cells[col-1] = strings.ReplaceAll(v, "\t", " ")
	return nil
}

func (r *tableRow) send(sheet string, number int, emit emitUnit) error {
	if number < 1 || number > 1<<31-1 {
		return errors.New("表格行号越界")
	}
	if r.size != 0 {
		if err := emit(sheet+" · 第 "+strconv.Itoa(number)+" 行", strings.Join(r.cells, "\t")); err != nil {
			return err
		}
	}
	clear(r.cells)
	r.cells = r.cells[:0]
	r.size = 0
	return nil
}

func (w *workbook) rows(s *xmlStream, sheet string, emit emitUnit) error {
	var row tableRow
	number, col := 0, 0
	inRow := false
	for {
		t, err := s.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "row":
				inRow = true
				number = intAttr(e, "r", number+1)
				col = 0
			case "c":
				if !inRow {
					continue
				}
				col++
				if ref := attr(e, "r"); ref != "" {
					col = column(ref)
				}
				if col < 1 || col > 16384 {
					return errors.New("Excel 单元格坐标无效")
				}
				v, err := w.cell(s, e)
				if err != nil {
					return err
				}
				if v != "" {
					if err := row.put(col, 1, v); err != nil {
						return err
					}
				}
			}
		case xml.EndElement:
			if e.Name.Local == "row" {
				if err := row.send(sheet, number, emit); err != nil {
					return err
				}
				inRow = false
			}
		}
	}
}

func (p *officeZIP) excel(emit emitUnit) error {
	parts, err := p.ordered("xl/workbook.xml", "sheet", sheetRE)
	if err != nil {
		return err
	}
	w := workbook{date1904: p.date1904}
	defer w.shared.close()
	if p.files["xl/styles.xml"] != nil {
		if err := p.read("xl/styles.xml", w.stylesXML); err != nil {
			return err
		}
	}
	if p.files["xl/sharedStrings.xml"] != nil {
		if err := p.read("xl/sharedStrings.xml", w.shared.load); err != nil {
			return err
		}
	}
	for _, part := range parts {
		err := p.read(part.path, func(s *xmlStream) error { return w.rows(s, part.name, emit) })
		if err != nil {
			return err
		}
	}
	return nil
}
