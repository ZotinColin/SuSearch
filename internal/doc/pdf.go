package doc

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	pdfreader "github.com/ledongthuc/pdf"
)

// This reader resolves objects lazily and does not cache them. Reader.Page(n)
// would re-read the first n-1 siblings for every page of a flat page tree.
func pdfChildren(node pdfreader.Value) (kids pdfreader.Value, count int, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("PDF 页树损坏")
		}
	}()
	root := node.Key("Root").Key("Pages")
	return root.Key("Kids"), int(root.Key("Count").Int64()), nil
}

// A malformed object can panic during resolution. Isolate that page, keeping
// the original page numbers of later hits. Font names are local to a page.
func pdfChild(kids pdfreader.Value, i int) (subtree pdfreader.Value, text string, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("PDF 页面损坏")
		}
	}()
	node := kids.Index(i)
	switch node.Key("Type").Name() {
	case "Pages":
		return node.Key("Kids"), "", nil
	case "Page":
		text, err = (pdfreader.Page{V: node}).GetPlainText(nil)
		if len(text) > maxUnit && utf8.RuneCountInString(text) > maxUnit {
			err = errUnitLimit
		}
		return subtree, strings.TrimSpace(text), err
	default:
		return subtree, "", errors.New("PDF 缺少页面")
	}
}

func pdf(path string, emit func(string, string) error) (string, error) {
	f, reader, err := pdfreader.Open(path)
	if err != nil {
		if errors.Is(err, pdfreader.ErrInvalidPassword) || strings.Contains(strings.ToLower(err.Error()), "encrypt") {
			return "", errors.New("不支持加密的 PDF 文档")
		}
		return "", err
	}
	defer f.Close()
	kids, total, err := pdfChildren(reader.Trailer())
	if err != nil {
		return "", err
	}
	if total <= 0 || total > 100000 {
		return "", errors.New("PDF 页数无效或超过 100000 页上限")
	}

	page, empty, bad, nodes := 0, 0, 0, 0
	var last error
	var walk func(pdfreader.Value, int) error
	walk = func(kids pdfreader.Value, depth int) error {
		if depth > 64 || kids.Len() == 0 {
			return errors.New("PDF 页树损坏")
		}
		for i := range kids.Len() {
			nodes++
			if nodes > 200000 || page >= total {
				return errors.New("PDF 页树与声明页数不符")
			}
			sub, text, err := pdfChild(kids, i)
			if !sub.IsNull() {
				if err := walk(sub, depth+1); err != nil {
					return err
				}
				continue
			}
			page++
			if err != nil {
				bad++
				last = err
				continue
			}
			if text == "" {
				empty++
				continue
			}
			if err := emit(fmt.Sprintf("第 %d 页", page), text); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(kids, 1); err != nil {
		return "", err
	}
	if bad == page {
		return "", last
	}
	var warnings []string
	if page < total {
		warnings = append(warnings, fmt.Sprintf("%d 页缺失", total-page))
	}
	if bad > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 页解析失败", bad))
	}
	if empty > 0 {
		warnings = append(warnings, fmt.Sprintf("%d 页无可提取文字，可能为空白页或扫描页（未做 OCR）", empty))
	}
	return strings.Join(warnings, "，"), nil
}
