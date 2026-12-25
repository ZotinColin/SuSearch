package doc

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// A bounded read window tracks the decoder's position, including any bytes
// buffered ahead. One malformed token cannot buffer an entire XML part.
type xmlStream struct {
	in    *io.LimitedReader
	dec   *xml.Decoder
	stack [128]xml.Name
	depth int
	root  bool
}

func newXML(r io.Reader) *xmlStream {
	in := &io.LimitedReader{R: r, N: 4*maxUnit + 4096}
	d := xml.NewDecoder(in)
	// Exported XML has already passed through decoded(). OOXML uses UTF-8.
	d.CharsetReader = func(_ string, src io.Reader) (io.Reader, error) { return src, nil }
	return &xmlStream{in: in, dec: d}
}

func (s *xmlStream) next() (xml.Token, error) {
	start := s.dec.InputOffset()
	// Only local names and the presence of a namespace prefix are needed.
	// RawToken avoids allocating a second token for namespace expansion.
	t, err := s.dec.RawToken()
	read := s.dec.InputOffset() - start
	if s.in.N == 0 || read > 4*maxUnit {
		return nil, errors.New("Office XML 单个标记过长")
	}
	s.in.N += read
	if err == io.EOF && !s.root {
		return nil, errors.New("Office XML 缺少根节点")
	}
	if err == io.EOF && s.depth != 0 {
		return nil, errors.New("Office XML 不完整")
	}
	if err != nil {
		return nil, err
	}
	switch e := t.(type) {
	case xml.StartElement:
		if read > maxUnit {
			return nil, errors.New("Office XML 单个标记缓冲超过 1 MiB")
		}
		if s.depth == len(s.stack) {
			return nil, errors.New("Office XML 嵌套过深")
		}
		s.root = true
		s.stack[s.depth] = e.Name
		s.depth++
	case xml.EndElement:
		if s.depth == 0 || s.stack[s.depth-1] != e.Name {
			return nil, errors.New("Office XML 标记不匹配")
		}
		s.depth--
	case xml.Directive:
		return nil, errors.New("Office XML 不支持 DTD")
	}
	return t, nil
}

func attr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func intAttr(e xml.StartElement, name string, fallback int) int {
	v := attr(e, name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

type officeZIP struct {
	files     map[string]*zip.File
	remaining uint64
	date1904  bool
}

func openXML(f *os.File, emit emitUnit) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return errors.New("Office ZIP 容器损坏或不完整")
	}
	p := officeZIP{files: make(map[string]*zip.File, len(z.File)), remaining: 2 << 30}
	var sheets, slides bool
	for _, file := range z.File {
		p.files[file.Name] = file
		sheets = sheets || strings.HasPrefix(file.Name, "xl/worksheets/")
		slides = slides || strings.HasPrefix(file.Name, "ppt/slides/")
	}
	switch {
	case p.files["word/document.xml"] != nil:
		return p.word(emit)
	case sheets || p.files["xl/workbook.xml"] != nil:
		return p.excel(emit)
	case slides || p.files["ppt/presentation.xml"] != nil:
		return p.slides(emit)
	default:
		return errors.New("未识别的 Office ZIP 容器")
	}
}

func (p *officeZIP) read(name string, parse func(*xmlStream) error) error {
	file := p.files[name]
	if file == nil {
		return fmt.Errorf("Office 文档缺少 %.256s", name)
	}
	if file.UncompressedSize64 > 1<<30 || file.UncompressedSize64 > p.remaining {
		return errors.New("Office 解压量超过限制")
	}
	p.remaining -= file.UncompressedSize64
	stream, err := file.Open()
	if err != nil {
		return err
	}
	defer stream.Close()
	return parse(newXML(stream))
}

type orderedPart struct {
	name, path string
	order      int
}

// Use workbook/presentation relationships, not ZIP order. Minimal exporters
// sometimes omit the main part and provide only numbered sheets/slides.
func (p *officeZIP) ordered(main, element string, pattern *regexp.Regexp) ([]orderedPart, error) {
	var parts []orderedPart
	if p.files[main] == nil {
		for name := range p.files {
			if m := pattern.FindStringSubmatch(name); m != nil {
				n, _ := strconv.Atoi(m[1])
				parts = append(parts, orderedPart{"Sheet" + m[1], name, n})
			}
		}
		sort.Slice(parts, func(i, j int) bool { return parts[i].order < parts[j].order })
		if len(parts) == 0 {
			return nil, fmt.Errorf("Office 文档缺少 %s", main)
		}
		return parts, nil
	}
	dir, base := path.Split(main)
	rels := make(map[string]string)
	err := p.read(dir+"_rels/"+base+".rels", func(s *xmlStream) error {
		for {
			t, err := s.next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			e, ok := t.(xml.StartElement)
			if !ok || e.Name.Local != "Relationship" || attr(e, "TargetMode") == "External" {
				continue
			}
			target, err := url.PathUnescape(attr(e, "Target"))
			if err != nil {
				return err
			}
			target = strings.ReplaceAll(target, "\\", "/")
			if !strings.HasPrefix(target, "/") {
				target = path.Join(dir, target)
			}
			rels[attr(e, "Id")] = strings.TrimPrefix(path.Clean(target), "/")
			if len(rels) > 65536 {
				return errors.New("Office 关联部件过多")
			}
		}
	})
	if err != nil {
		return nil, err
	}
	err = p.read(main, func(s *xmlStream) error {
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
				case "workbookPr":
					mode := attr(e, "date1904")
					p.date1904 = mode == "1" || mode == "true"
				case element:
					var id string
					for _, a := range e.Attr {
						if a.Name.Local == "id" && a.Name.Space != "" {
							id = a.Value
						}
					}
					file, ok := rels[id]
					if !ok {
						return fmt.Errorf("Office 文档缺少关联部件（%.128s）", id)
					}
					name := attr(e, "name")
					if len(name) > 1024 || len(parts) >= 65536 {
						return errors.New("Office 工作表或幻灯片超限")
					}
					parts = append(parts, orderedPart{name, file, len(parts) + 1})
				}
			case xml.EndElement:
				// Some presentations repeat slide IDs in section metadata.
				if e.Name.Local == "sheets" || e.Name.Local == "sldIdLst" {
					return nil
				}
			}
		}
	})
	return parts, err
}

// Join styled runs, excluding phonetic annotations. For a nonzero depth,
// consume only the subtree whose opening token has just been read.
func (s *xmlStream) rich(depth int) (string, error) {
	var b strings.Builder
	var phonetic, text bool
	for {
		t, err := s.next()
		if err == io.EOF && depth == 0 {
			return b.String(), nil
		}
		if err != nil {
			return "", err
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "t":
				text = true
			case "rPh":
				phonetic = true
			case "tab":
				b.WriteByte('\t')
			case "br", "cr":
				b.WriteByte('\n')
			}
		case xml.CharData:
			if text && !phonetic {
				b.Write(e)
			}
		case xml.EndElement:
			if s.depth < depth {
				return b.String(), nil
			}
			switch e.Name.Local {
			case "t":
				text = false
			case "rPh":
				phonetic = false
			case "p":
				b.WriteByte('\n')
			}
		}
		if b.Len() > 4*maxUnit {
			return "", errUnitLimit
		}
	}
}

var headerRE = regexp.MustCompile(`^word/(header|footer)([0-9]*)\.xml$`)
var slideRE = regexp.MustCompile(`^ppt/slides/slide([0-9]+)\.xml$`)
var sheetRE = regexp.MustCompile(`^xl/worksheets/sheet([0-9]+)\.xml$`)

func (p *officeZIP) word(emit emitUnit) error {
	parts := []string{"word/document.xml"}
	for name := range p.files {
		if headerRE.MatchString(name) {
			parts = append(parts, name)
		}
	}
	sort.Strings(parts[1:])
	for _, part := range parts {
		prefix := ""
		if m := headerRE.FindStringSubmatch(part); m != nil {
			label := "页眉"
			if m[1] == "footer" {
				label = "页脚"
			}
			if m[2] == "" {
				m[2] = "1"
			}
			prefix = label + " " + m[2] + " · "
		}
		if err := p.read(part, func(s *xmlStream) error { return s.paragraphs(prefix, emit) }); err != nil {
			return err
		}
	}
	return nil
}

func (s *xmlStream) paragraphs(prefix string, emit emitUnit) error {
	n := 0
	for {
		t, err := s.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if e, ok := t.(xml.StartElement); ok && e.Name.Local == "p" {
			n++
			body, err := s.rich(s.depth)
			if err != nil {
				return err
			}
			if err := emit(prefix+"第 "+strconv.Itoa(n)+" 段", strings.TrimSpace(body)); err != nil {
				return err
			}
		}
	}
}

func (p *officeZIP) slides(emit emitUnit) error {
	parts, err := p.ordered("ppt/presentation.xml", "sldId", slideRE)
	if err != nil {
		return err
	}
	for i, part := range parts {
		err := p.read(part.path, func(s *xmlStream) error {
			body, err := s.rich(0)
			if err != nil {
				return err
			}
			return emit("第 "+strconv.Itoa(i+1)+" 页", strings.TrimSpace(body))
		})
		if err != nil {
			return err
		}
	}
	return nil
}
