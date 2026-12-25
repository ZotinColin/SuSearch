package doc

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

func isHTML(head []byte) bool {
	tok := html.NewTokenizer(bytes.NewReader(head))
	for {
		switch tok.Next() {
		case html.CommentToken:
			continue
		case html.DoctypeToken:
			parts := strings.Fields(string(tok.Text()))
			return len(parts) != 0 && strings.EqualFold(parts[0], "html")
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tok.TagName()
			switch string(name) {
			case "html", "head", "meta", "body", "table", "div", "p", "style":
				return true
			}
			return false
		case html.TextToken:
			if len(bytes.TrimSpace(tok.Text())) > 0 {
				return false
			}
		default:
			return false
		}
	}
}

// Recognize HTML exports and Office 2003 XML by their root element. Never
// treat arbitrary XML or binary containers as searchable Office text.
func markup(src io.Reader, emit emitUnit) error {
	r := bufio.NewReaderSize(src, 8192)
	head, err := r.Peek(8192)
	if err != nil && err != io.EOF {
		return err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(head), []byte("<")) {
		return errors.New("文件格式与 Office 扩展名不符，或文件已损坏")
	}
	if isHTML(head) {
		return htmlExport(r, emit)
	}
	s := newXML(r)
	for {
		t, err := s.next()
		if err != nil {
			return err
		}
		if e, ok := t.(xml.StartElement); ok {
			switch e.Name.Local {
			case "Workbook":
				return spreadsheetXML(s, emit)
			case "wordDocument":
				return s.paragraphs("", emit)
			default:
				return errors.New("未识别的 Office XML 格式")
			}
		}
	}
}

func spreadsheetXML(s *xmlStream, emit emitUnit) error {
	var sheet string
	var row tableRow
	var value strings.Builder
	var data bool
	var table, number, col, span int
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
			case "Worksheet":
				table++
				number = 0
				sheet = attr(e, "Name")
				if sheet == "" {
					sheet = "表 " + strconv.Itoa(table)
				}
				if len(sheet) > 1024 {
					return errors.New("表名过长")
				}
			case "Row":
				number = intAttr(e, "Index", number+1)
			case "Cell":
				col = intAttr(e, "Index", len(row.cells)+1)
				span = 1 + intAttr(e, "MergeAcross", 0)
				value.Reset()
			case "Data":
				data = true
			}
		case xml.CharData:
			if data {
				value.Write(e)
				if value.Len() > 4*maxUnit {
					return errUnitLimit
				}
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "Data":
				data = false
			case "Cell":
				if err := row.put(col, span, strings.TrimSpace(value.String())); err != nil {
					return err
				}
			case "Row":
				if err := row.send(sheet, number, emit); err != nil {
					return err
				}
			}
		}
	}
}

func htmlExport(r io.Reader, emit emitUnit) error {
	tok := html.NewTokenizer(r)
	tok.SetMaxBuf(4*maxUnit + 1)
	var text strings.Builder
	var ignored, sheet string
	var table, number, paragraph, span int
	var row tableRow
	var inRow bool
	flushParagraph := func() error {
		v := strings.TrimSpace(text.String())
		text.Reset()
		if v == "" {
			return nil
		}
		paragraph++
		return emit("第 "+strconv.Itoa(paragraph)+" 段", v)
	}
	flushCell := func() error {
		if span == 0 {
			return nil
		}
		err := row.put(len(row.cells)+1, span, strings.TrimSpace(text.String()))
		text.Reset()
		span = 0
		return err
	}
	flushRow := func() error {
		if !inRow {
			return nil
		}
		if err := flushCell(); err != nil {
			return err
		}
		inRow = false
		return row.send(sheet, number, emit)
	}
	for {
		kind := tok.Next()
		switch kind {
		case html.ErrorToken:
			if err := tok.Err(); err != io.EOF {
				return err
			}
			if err := flushRow(); err != nil {
				return err
			}
			return flushParagraph()
		case html.TextToken:
			if ignored == "" && (!inRow || span != 0) {
				text.Write(tok.Text())
				if text.Len() > 4*maxUnit {
					return errUnitLimit
				}
			}
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			t := tok.Token()
			end := kind == html.EndTagToken
			if ignored != "" {
				if end && ignored == t.Data {
					ignored = ""
				}
				continue
			}
			switch t.Data {
			case "head", "style", "script", "title":
				if kind == html.StartTagToken {
					ignored = t.Data
				}
			case "br":
				text.WriteByte('\n')
			case "p", "div", "li", "h1", "h2", "h3":
				if !inRow {
					if err := flushParagraph(); err != nil {
						return err
					}
				}
			case "table":
				if end {
					if err := flushRow(); err != nil {
						return err
					}
					continue
				}
				if inRow {
					return errors.New("暂不支持嵌套的 HTML 表格")
				}
				if err := flushParagraph(); err != nil {
					return err
				}
				table++
				number = 0
				sheet = "表 " + strconv.Itoa(table)
			case "tr":
				if err := flushRow(); err != nil {
					return err
				}
				if !end {
					if err := flushParagraph(); err != nil {
						return err
					}
					number++
					inRow = true
				}
			case "th", "td":
				if !inRow {
					continue
				}
				if err := flushCell(); err != nil {
					return err
				}
				if !end {
					span = 1
					for _, a := range t.Attr {
						if a.Key == "colspan" {
							span, _ = strconv.Atoi(a.Val)
							if span < 1 || span > 16384 {
								return errors.New("表格列号越界")
							}
						}
					}
				}
			}
		}
	}
}
