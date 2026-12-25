// Package doc streams searchable units in document order. Location labels are
// kept separate from body text so the index can show source context.
package doc

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	maxUnit = 1 << 20
	maxText = 128 << 20
)

type emitUnit = func(location, body string) error

var errTextLimit = errors.New("提取文本超过 128 MiB，仅索引上限内的完整条目")
var errUnitLimit = errors.New("单行、单段或单页超过 1,048,576 字符")

// Eligible skips Office lock files and non-document file extensions.
func Eligible(path string) bool {
	return !strings.HasPrefix(filepath.Base(path), "~$") && Supported(strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")))
}

// Supported accepts a lowercase extension without a leading dot.
func Supported(ext string) bool {
	switch ext {
	case "txt", "md", "csv", "tsv", "pdf", "docx", "xlsx", "xlsm", "pptx", "doc", "xls", "ppt":
		return true
	}
	return false
}

// Extract stops on the first callback error. A warning with nil error means
// all units already delivered can be indexed.
func Extract(path string, emit emitUnit) (warning string, err error) {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if !Supported(ext) {
		return "", errors.New("不支持该文件类型")
	}
	total := 0
	warning, err = extract(path, ext, func(location, body string) error {
		if strings.TrimSpace(body) == "" {
			return nil
		}
		if len(body) > maxUnit && utf8.RuneCountInString(body) > maxUnit {
			return errUnitLimit
		}
		total += len(body)
		if total > maxText {
			return errTextLimit
		}
		return emit(location, body)
	})
	if errors.Is(err, errTextLimit) {
		return errTextLimit.Error(), nil
	}
	return warning, err
}

func extract(path, ext string, emit emitUnit) (string, error) {
	if ext == "pdf" {
		return pdf(path, emit)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	switch ext {
	case "txt", "md", "csv", "tsv":
		r, err := decoded(f)
		if err != nil {
			return "", err
		}
		return "", lines(r, ext, emit)
	}
	var prefix [8]byte
	n, err := f.ReadAt(prefix[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	head := prefix[:n]
	switch {
	case bytes.HasPrefix(head, []byte("PK")):
		return "", openXML(f, emit)
	case bytes.Equal(head, []byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1")),
		n >= 2 && head[0] == 9 && (head[1] == 0 || head[1] == 2 || head[1] == 4 || head[1] == 8):
		return legacy(path, ext, emit)
	case bytes.HasPrefix(head, []byte("{\\rtf")):
		return "", rtf(f, emit)
	default:
		r, err := decoded(f)
		if err != nil {
			return "", err
		}
		return "", markup(r, emit)
	}
}
