package doc

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	mailHeaderLimit = 256 << 10
	mailBodyLimit   = 8 << 20
)

var errMailLimit = errors.New("邮件内容超过 8 MiB，仅保留已提取的完整条目")

func email(f *os.File, ext string, emit emitUnit) (string, error) {
	parse := eml
	if ext == "msg" {
		parse = outlook
	}
	limit := mailBodyLimit
	err := parse(f, func(at, body string) error {
		limit -= len(body)
		if limit < 0 {
			return errMailLimit
		}
		return emit(at, body)
	})
	if errors.Is(err, errMailLimit) {
		return errMailLimit.Error(), nil
	}
	return "", err
}

func eml(f *os.File, emit emitUnit) error {
	// net/mail reads until the first empty line. Limit that read even
	// when a renamed or truncated file has no header terminator.
	r := &io.LimitedReader{R: f, N: mailHeaderLimit}
	m, err := mail.ReadMessage(r)
	if err != nil || len(m.Header) == 0 || r.N == 0 {
		return errors.New("邮件头无效或超过 256 KiB")
	}
	r.N = 1<<63 - 1
	decoder := mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
	for _, field := range []struct{ key, label string }{
		{"Subject", "主题"}, {"From", "发件人"}, {"To", "收件人"}, {"Cc", "抄送"},
	} {
		for _, raw := range m.Header[field.key] {
			v, err := decoder.DecodeHeader(raw)
			if err != nil {
				return errors.New("无法识别邮件头字符集")
			}
			if !utf8.ValidString(v) {
				v, _ = simplifiedchinese.GB18030.NewDecoder().String(v)
			}
			if strings.ContainsRune(v, 0) {
				return errBinary
			}
			if err := emit(field.label, v); err != nil {
				return err
			}
		}
	}
	_, err = mailPart(textproto.MIMEHeader(m.Header), m.Body, 0, emit)
	return err
}

// Stop at the first non-empty inline text representation. A typical EML
// repeats the same message as plain text and HTML before its attachments.
func mailPart(h textproto.MIMEHeader, r io.Reader, depth int, emit emitUnit) (bool, error) {
	kind, attrs, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if kind == "attachment" || attrs["filename"] != "" {
		return false, nil
	}
	media := "text/plain"
	var params map[string]string
	if ct := h.Get("Content-Type"); ct != "" {
		var err error
		media, params, err = mime.ParseMediaType(ct)
		if err != nil {
			return false, errors.New("邮件内容类型无效")
		}
	}
	if params["name"] != "" {
		return false, nil
	}
	if strings.HasPrefix(media, "multipart/") {
		if depth >= 8 || params["boundary"] == "" {
			return false, errors.New("邮件分段无效或嵌套过深")
		}
		parts := multipart.NewReader(r, params["boundary"])
		for {
			part, err := parts.NextRawPart()
			if err == io.EOF {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if found, err := mailPart(part.Header, part, depth+1, emit); found || err != nil {
				return found, err
			}
		}
	}
	if media != "text/plain" && media != "text/html" {
		return false, nil
	}
	switch strings.ToLower(h.Get("Content-Transfer-Encoding")) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "", "7bit", "8bit", "binary":
	default:
		return false, errors.New("无法识别邮件正文传输编码")
	}
	return mailBody(r, params["charset"], media == "text/html", emit)
}

func mailReader(src io.Reader, label string, html bool) (io.Reader, error) {
	r := bufio.NewReader(src)
	head, err := r.Peek(1024)
	if err != nil && err != io.EOF {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(head, []byte("\xff\xfe")):
		label = "utf-16le"
		r.Discard(2)
	case bytes.HasPrefix(head, []byte("\xfe\xff")):
		label = "utf-16be"
		r.Discard(2)
	case bytes.HasPrefix(head, []byte("\xef\xbb\xbf")):
		label = "utf-8"
		r.Discard(3)
	case label == "" || strings.EqualFold(label, "us-ascii"):
		label = "utf-8"
		if html {
			_, name, _ := charset.DetermineEncoding(head, "")
			if name != "windows-1252" {
				label = name
			}
		}
		if label == "utf-8" && !utf8.Valid(head) {
			// Do not mistake a truncated final UTF-8 rune for a GB export.
			end := len(head) - 1
			for end > 0 && !utf8.RuneStart(head[end]) {
				end--
			}
			if utf8.FullRune(head[end:]) || !utf8.Valid(head[:end]) {
				label = "gb18030"
			}
		}
	}
	reader, err := charset.NewReaderLabel(label, r)
	if err != nil {
		return nil, errors.New("无法识别邮件字符集")
	}
	return reader, nil
}

func mailBody(src io.Reader, label string, html bool, emit emitUnit) (bool, error) {
	reader, err := mailReader(src, label, html)
	if err != nil {
		return false, err
	}
	found := false
	send := func(at, body string) error {
		if strings.TrimSpace(body) == "" {
			return nil
		}
		found = true
		return emit("正文 · "+at, body)
	}
	if html {
		err = htmlText(reader, send)
	} else {
		err = lines(reader, "txt", send)
	}
	return found, err
}
