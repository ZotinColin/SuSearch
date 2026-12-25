package doc

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// htmlText handles web pages and mail, where tables are often nested for
// layout. Keep inline markup together and discard non-visible content.
func htmlText(r io.Reader, emit emitUnit) error {
	t := html.NewTokenizer(r)
	t.SetMaxBuf(4*maxUnit + 1)
	var b strings.Builder
	var hidden string
	var paragraph int
	flush := func() error {
		s := strings.TrimSpace(b.String())
		b.Reset()
		if s == "" {
			return nil
		}
		paragraph++
		return emit("第 "+strconv.Itoa(paragraph)+" 段", s)
	}
	for {
		kind := t.Next()
		switch kind {
		case html.ErrorToken:
			if err := t.Err(); err != io.EOF {
				return err
			}
			return flush()
		case html.TextToken:
			if hidden != "" {
				continue
			}
			text := t.Text()
			if bytes.IndexByte(text, 0) >= 0 || !utf8.Valid(text) {
				return errBinary
			}
			if b.Len()+len(text) > 4*maxUnit {
				return errUnitLimit
			}
			b.Write(text)
		case html.StartTagToken, html.SelfClosingTagToken, html.EndTagToken:
			name, _ := t.TagName()
			tag := string(name)
			if hidden != "" {
				if kind == html.EndTagToken && hidden == tag || hidden == "head" && tag == "body" {
					hidden = ""
				}
				continue
			}
			switch tag {
			case "script", "style", "head", "title", "template":
				if kind == html.StartTagToken {
					hidden = tag
				}
			case "br", "p", "div", "li", "tr", "td", "th", "pre", "blockquote",
				"article", "section", "h1", "h2", "h3", "h4", "h5", "h6":
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
}
