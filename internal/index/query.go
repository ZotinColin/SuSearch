package index

import (
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

type Query struct {
	Text, Scope, Ext string
	MatchAll         bool
	Offset, Limit    int
}

var caseFolder = cases.Fold()

// Normalize whitespace and reserve the gram separator for indexing.
func space(r rune) bool { return unicode.IsSpace(r) || r >= 0x1c && r <= 0x1f }

func squash(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	pending := false
	for _, r := range s {
		if space(r) {
			pending = b.Len() > 0
			continue
		}
		if pending {
			b.WriteByte(' ')
			pending = false
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func fold(s string) string {
	// ASCII and basic Han characters need only ASCII case conversion.
	// Fall back for the entire string to preserve combining sequences.
	for _, r := range s {
		if r >= utf8.RuneSelf && (r < 0x4e00 || r > 0x9fff) {
			return squash(caseFolder.String(norm.NFKC.String(s)))
		}
	}
	return squash(s)
}

func normalizeUnit(s string) (string, error) {
	const maxUnit = 1 << 20
	if len(s) < 32<<10 {
		return fold(s), nil
	}
	// NFKC can expand a single code point into a long phrase. Limit even
	// temporary storage while normalizing an unusually large page.
	stream := transform.NewReader(strings.NewReader(s), transform.Chain(norm.NFKC, caseFolder))
	data, err := io.ReadAll(io.LimitReader(stream, maxUnit*utf8.UTFMax+1))
	if err != nil {
		return "", err
	}
	if utf8.RuneCount(data) > maxUnit {
		return "", errors.New("单行、单段或单页规范化后超过 1,048,576 字符")
	}
	return squash(string(data)), nil
}

const separator = "\x1f"

// Inserting a separator between characters gives the trigram tokenizer
// a posting for every character and adjacent pair, including Chinese.
func indexed(value string) string {
	var b strings.Builder
	b.Grow(len(value) + utf8.RuneCountInString(value) + 1)
	b.WriteString(separator)
	for _, r := range value {
		b.WriteRune(r)
		b.WriteString(separator)
	}
	return b.String()
}

type filter struct {
	groups                          [][]string // OR of groups, AND within each group.
	words, name, content, path, ext []string
}

func formats(value string) []string {
	exts := strings.FieldsFunc(fold(value), func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	for i, v := range exts {
		exts[i] = strings.TrimLeft(v, "*.")
	}
	return exts
}

func parse(q Query) (filter, error) {
	var f filter
	text := strings.NewReplacer("“", `"`, "”", `"`).Replace(q.Text)
	join := false
	consume := func(token string) {
		switch token {
		case "AND", "OR", "|":
			join = token == "AND"
			return
		}
		key, val, ok := strings.Cut(token, ":")
		key = strings.ToLower(key)
		if !ok || key != "name" && key != "content" && key != "path" && key != "ext" {
			key, val = "", token
		}
		val = fold(strings.ReplaceAll(val, `"`, ""))
		if val == "" {
			return
		}
		switch key {
		case "name":
			f.name = append(f.name, val)
		case "content":
			f.content = append(f.content, val)
		case "path":
			f.path = append(f.path, strings.ReplaceAll(val, `\`, "/"))
		case "ext":
			f.ext = append(f.ext, formats(val)...)
		default:
			f.words = append(f.words, val)
			if (join || q.MatchAll) && len(f.groups) > 0 {
				last := len(f.groups) - 1
				f.groups[last] = append(f.groups[last], val)
			} else {
				f.groups = append(f.groups, []string{val})
			}
			join = false
		}
	}
	// Backslashes remain literal. An unfinished phrase is searchable while typing.
	quoted := false
	start := 0
	for i, r := range text {
		if r == '"' {
			quoted = !quoted
		}
		if !quoted && space(r) {
			if i > start {
				consume(text[start:i])
			}
			start = i + utf8.RuneLen(r)
		}
	}
	if start < len(text) {
		consume(text[start:])
	}
	if len(f.words)+len(f.name)+len(f.content) > 64 {
		return f, errors.New("单次查询最多 64 个关键词")
	}
	return f, nil
}

func expression(words []string) string {
	grams := make([]string, 0, 48)
	add := func(gram string) {
		if !slices.Contains(grams, gram) {
			grams = append(grams, gram)
		}
	}
	// Probe up to 12 evenly spaced pairs per word. The literal check below
	// rejects false positives such as AB---BC for the query ABC.
	for _, word := range words {
		r := []rune(word)
		n := len(r) - 1
		if n == 0 {
			add(separator + word + separator)
		}
		for i := 0; i < min(n, 12); i++ {
			j := i
			if n > 12 {
				j = i * (n - 1) / 11
			}
			add(string(r[j]) + separator + string(r[j+1]))
		}
		if len(grams) >= 48 {
			grams = grams[:48]
			break
		}
	}
	for i, v := range grams {
		grams[i] = `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return strings.Join(grams, " AND ")
}

func (f filter) probes(required []string, partial bool) string {
	if !partial {
		return expression(slices.Concat(required, f.words))
	}
	groups := make([]string, len(f.groups))
	for i, words := range f.groups {
		groups[i] = "(" + expression(words) + ")"
	}
	union := "(" + strings.Join(groups, " OR ") + ")"
	if len(required) > 0 {
		return expression(required) + " AND " + union
	}
	return union
}

func containsAll(value string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(value, w) {
			return false
		}
	}
	return true
}

func (f filter) matches(value string, partial bool) bool {
	if !partial {
		return containsAll(value, f.words)
	}
	matched := 0
	for _, group := range f.groups {
		if containsAll(value, group) {
			matched++
		}
	}
	// Do not repeat a hit that was already emitted in the all-words pass.
	return matched > 0 && matched < len(f.groups)
}

func (f filter) fileMatch(path, name string) bool {
	if len(f.path) > 0 && !containsAll(fold(strings.ReplaceAll(path, `\`, "/")), f.path) {
		return false
	}
	return len(f.name) == 0 || containsAll(fold(name), f.name)
}

// Keywords returns the normalized literals available for preview highlighting.
func Keywords(q Query) []string {
	f, err := parse(q)
	if err != nil {
		return nil
	}
	return slices.Concat(f.words, f.name, f.content)
}
