package doc

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

var errBinary = errors.New("文件包含二进制数据或缺少 UTF-16 字节序标记")

func decoded(f *os.File) (io.Reader, error) {
	reader := bufio.NewReader(f)
	head, err := reader.Peek(reader.Size())
	if err != nil && err != io.EOF {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(head, []byte("\xff\xfe")), bytes.HasPrefix(head, []byte("\xfe\xff")):
		return unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Reader(reader), nil
	case bytes.IndexByte(head, 0) >= 0:
		// A consistent zero byte in ASCII pairs identifies common BOM-less
		// UTF-16 exports. Do not guess when both byte orders are plausible.
		var zeros [2]int
		for i, b := range head {
			if b == 0 {
				zeros[i%2]++
			}
		}
		if zeros[0] == 0 && zeros[1] >= 3 && zeros[1]*5 >= len(head) {
			return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Reader(reader), nil
		}
		if zeros[1] == 0 && zeros[0] >= 3 && zeros[0]*5 >= len(head) {
			return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder().Reader(reader), nil
		}
		return nil, errBinary
	case bytes.HasPrefix(head, []byte("\xef\xbb\xbf")):
		reader.Discard(3)
		return reader, nil
	}

	// GB18030 is common in exports with a long ASCII preamble. Validate
	// UTF-8 in bounded blocks and keep incomplete code points between reads.
	ok := utf8.Valid(head)
	if err != io.EOF {
		ok, err = validUTF8(reader)
		if err != nil {
			return nil, err
		}
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		reader.Reset(f)
	}
	if !ok {
		return simplifiedchinese.GB18030.NewDecoder().Reader(reader), nil
	}
	return reader, nil
}

func validUTF8(r io.Reader) (bool, error) {
	buf := make([]byte, 32*1024)
	tail, read := 0, 0
	for read < maxText {
		n, err := r.Read(buf[tail:])
		read += n
		block := buf[:tail+n]
		if err == io.EOF {
			return utf8.Valid(block), nil
		}
		if err != nil {
			return false, err
		}
		end := len(block)
		for end > 0 && end > len(block)-utf8.UTFMax && !utf8.RuneStart(block[end-1]) {
			end--
		}
		if end > 0 && !utf8.FullRune(block[end-1:]) {
			end--
		} else {
			end = len(block)
		}
		if !utf8.Valid(block[:end]) {
			return false, nil
		}
		tail = copy(buf, block[end:])
	}
	return true, nil
}

func splitLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		if data[i] == '\r' {
			if i+1 == len(data) && !atEOF {
				return 0, nil, nil
			}
			if i+1 < len(data) && data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
		}
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func lines(r io.Reader, ext string, emit emitUnit) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 4*maxUnit+2)
	scanner.Split(splitLines)
	var delimiter byte
	switch ext {
	case "csv":
		delimiter = ','
	case "tsv":
		delimiter = '\t'
	}
	var record strings.Builder
	var quoted bool
	number := 0
	send := func(text string) error {
		number++
		return emit("第 "+strconv.Itoa(number)+" 行", text)
	}
	for scanner.Scan() {
		raw := scanner.Bytes()
		if bytes.IndexByte(raw, 0) >= 0 {
			return errBinary
		}
		if delimiter == 0 {
			if err := send(string(raw)); err != nil {
				return err
			}
			continue
		}

		// Stream fields straight into a single row instead of allocating a
		// string per column. Keep quoted newlines inside their logical row.
		start := !quoted
		if quoted {
			record.WriteByte('\n')
		} else {
			record.Grow(len(raw))
		}
		for i := 0; i < len(raw); i++ {
			b := raw[i]
			switch {
			case b == '"' && !quoted && start:
				quoted = true
			case b == '"' && quoted:
				if i+1 < len(raw) && raw[i+1] == '"' {
					record.WriteByte('"')
					i++
				} else {
					quoted = false
				}
			case b == delimiter && !quoted:
				record.WriteByte('\t')
				start = true
				continue
			case b == '\t':
				record.WriteByte(' ')
			default:
				record.WriteByte(b)
			}
			start = false
		}
		if record.Len() > 4*maxUnit {
			return errUnitLimit
		}
		if !quoted {
			if err := send(record.String()); err != nil {
				return err
			}
			record.Reset()
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if quoted {
		return send(record.String())
	}
	return nil
}
