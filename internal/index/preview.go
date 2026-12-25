package index

import (
	"context"
	"strings"
	"unicode/utf8"
)

func preview(units []rawUnit) string {
	var b strings.Builder
	remaining := 2000
	for _, u := range units {
		if remaining <= 1 {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
			remaining--
		}
		chunk := prefix(string(u[1]), remaining)
		b.WriteString(chunk)
		remaining -= utf8.RuneCountInString(chunk)
	}
	return b.String()
}

func prefix(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func suffix(s string, n int) string {
	at := len(s)
	for n > 0 && at > 0 {
		_, size := utf8.DecodeLastRuneInString(s[:at])
		at -= size
		n--
	}
	return s[at:]
}

func neighbors(units []rawUnit, i int) (string, string) {
	var before, after []string
	for _, u := range units[max(0, i-2):i] {
		before = append(before, suffix(string(u[1]), 350))
	}
	for _, u := range units[i+1 : min(i+3, len(units))] {
		after = append(after, prefix(string(u[1]), 350))
	}
	// Detach the snippets from a potentially multi-MiB neighboring page.
	return strings.Clone(suffix(strings.Join(before, "\n"), 350)), strings.Clone(prefix(strings.Join(after, "\n"), 350))
}

func excerpt(body, normalized string, words []string) string {
	if len(body) <= 2400 || len(prefix(body, 2400)) == len(body) {
		return body
	}
	pos := len(normalized)
	var first string
	for _, word := range words {
		if i := strings.Index(normalized, word); i >= 0 && i < pos {
			pos = i
			first = word
		}
	}
	start := max(0, utf8.RuneCountInString(normalized[:pos])-480)
	chunk := clip(body, start)
	// Normalization may collapse thousands of tabs or expand one glyph.
	// Keep the matched text visible when the two offsets no longer align.
	if !strings.Contains(fold(chunk), first) {
		if i := strings.Index(body, first); i >= 0 {
			return clip(body, max(0, utf8.RuneCountInString(body[:i])-480))
		}
		return clip(normalized, start)
	}
	return chunk
}

func clip(body string, start int) string {
	offset := len(prefix(body, start))
	chunk := prefix(body[offset:], 2200)
	if offset+len(chunk) < len(body) {
		chunk += "…"
	}
	if offset > 0 {
		chunk = "…" + chunk
	}
	return chunk
}

func columnName(i int) string {
	label := ""
	for i > 0 {
		i--
		label = string(rune('A'+i%26)) + label
		i /= 26
	}
	return label
}

func columns(ctx context.Context, body string, words []string) string {
	var cells []string
	i := 0
	for value := range strings.SplitSeq(body, "\t") {
		i++
		if i%64 == 0 && ctx.Err() != nil {
			return ""
		}
		if value == "" {
			continue
		}
		normalized := fold(value)
		for _, w := range words {
			if strings.Contains(normalized, w) {
				cells = append(cells, columnName(i))
				break
			}
		}
		if len(cells) == 12 {
			break
		}
	}
	if len(cells) == 0 {
		return ""
	}
	return " · " + strings.Join(cells, "/") + " 列"
}

func headings(first []rawUnit, location, body string) []string {
	if len(first) == 0 {
		return nil
	}
	label := "第 1 行"
	if i := strings.LastIndex(location, " · 第 "); i >= 0 {
		label = location[:i] + " · " + label
	}
	if location == label || string(first[0][0]) != label {
		return nil
	}
	row := string(first[0][1])
	if strings.Count(row, "\t") != strings.Count(body, "\t") {
		return nil
	}
	titles := strings.Split(row, "\t")
	n := 0
	for _, title := range titles {
		if utf8.RuneCountInString(title) > 18 {
			return nil
		}
		if title != "" {
			n++
		}
	}
	if n < 2 {
		return nil
	}
	return titles
}
