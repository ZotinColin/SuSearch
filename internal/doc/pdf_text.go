package doc

import (
	"strings"
	"unicode/utf8"

	pdfreader "github.com/ledongthuc/pdf"
)

type pdfPageText struct {
	strings.Builder
	missing bool
	forms   int
}

func (p *pdfPageText) put(text string) {
	for _, ch := range text {
		switch {
		case ch == utf8.RuneError || ch == 0 || ch == 0xffff || (ch >= 0xe000 && ch <= 0xf8ff):
			// Do not join phrases across a glyph we could not identify.
			p.missing = true
			ch = ' '
		case ch == '\ufeff':
			continue
		}
		p.WriteRune(ch)
		if p.Len() > maxUnit*4 {
			panic(errUnitLimit)
		}
	}
}

// Fonts are scoped to a resource dictionary, including nested Form XObjects.
// Decode only fonts selected by a text operator, never every font on the page.
func (p *pdfPageText) read(content, resources pdfreader.Value, selected pdfDecoder, depth int) {
	if content.IsNull() {
		return
	}
	if depth > 8 || p.forms > 256 {
		p.missing = true
		return
	}
	fonts := map[string]pdfDecoder{}
	var saved []pdfDecoder
	skip := 0
	show := func(value pdfreader.Value) {
		if value.RawString() == "" {
			return
		}
		if selected == nil {
			p.put("\ufffd")
			return
		}
		p.put(selected(value.RawString()))
	}
	pdfreader.Interpret(content, func(stk *pdfreader.Stack, op string) {
		defer func() {
			for stk.Len() > 0 {
				stk.Pop()
			}
		}()
		// ActualText carries the logical replacement for the whole marked
		// sequence. Do not index its visual glyphs a second time.
		if skip > 0 && op != "Tf" && op != "q" && op != "Q" {
			switch op {
			case "BMC", "BDC":
				skip++
			case "EMC":
				skip--
			}
			return
		}
		switch op {
		case "BDC":
			dict := stk.Pop()
			if dict.Kind() == pdfreader.Name {
				dict = resources.Key("Properties").Key(dict.Name())
			}
			if actual := dict.Key("ActualText"); actual.Kind() == pdfreader.String {
				p.put(actual.Text())
				skip = 1
			}
		case "q":
			saved = append(saved, selected)
		case "Q":
			if n := len(saved); n > 0 {
				selected = saved[n-1]
				saved = saved[:n-1]
			}
		case "BT", "T*":
			p.put("\n")
		case "Td", "TD":
			if stk.Pop().Float64() != 0 {
				p.put("\n")
			}
		case "Tf":
			stk.Pop()
			name := stk.Pop().Name()
			var ok bool
			if selected, ok = fonts[name]; !ok {
				selected = pdfFont(resources.Key("Font").Key(name))
				fonts[name] = selected
			}
		case "'", "\"":
			p.put("\n")
			show(stk.Pop())
		case "Tj":
			show(stk.Pop())
		case "TJ":
			a := stk.Pop()
			for i := range a.Len() {
				if val := a.Index(i); val.Kind() == pdfreader.String {
					show(val)
				}
			}
		case "Do":
			obj := resources.Key("XObject").Key(stk.Pop().Name())
			if obj.Key("Subtype").Name() == "Form" {
				local := obj.Key("Resources")
				if local.IsNull() {
					local = resources
				}
				p.forms++
				p.put("\n")
				p.read(obj, local, selected, depth+1)
			}
		}
	})
}
