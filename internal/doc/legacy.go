package doc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/richardlehane/mscfb"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

func u16(data []byte) int { return int(binary.LittleEndian.Uint16(data)) }
func u32(data []byte) int { return int(binary.LittleEndian.Uint32(data)) }

func wideText(data []byte) string {
	s, _ := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder().Bytes(data)
	return string(s)
}

func westernText(data []byte) string {
	s, _ := charmap.Windows1252.NewDecoder().Bytes(data)
	return string(s)
}

var errOfficeLocked = errors.New("不支持加密的 Office 文档")

// An OLE container may carry a modern Office extension or embedded documents.
// Use only the primary streams at the root and never read metadata or attachments.
func legacy(path, ext string, emit func(string, string) error) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return "", err
	}
	limit := map[string]int64{"doc": 25, "xls": 32, "ppt": 64}[ext]
	if limit == 0 {
		limit = 64
	}
	if stat.Size() > limit<<20 {
		return "", fmt.Errorf("旧版 .%s 文件超过 %d MiB 解析上限", ext, limit)
	}
	var head [2]byte
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return "", err
	}
	if head[0] == 9 { // BIFF without a compound wrapper
		data, err := io.ReadAll(io.LimitReader(f, 32<<20))
		if err != nil {
			return "", err
		}
		return "", readBIFF(data, emit)
	}
	compound, err := mscfb.New(f)
	if err != nil {
		return "", fmt.Errorf("OLE 容器无法读取（%w）", err)
	}
	root := map[string]*mscfb.File{}
	for _, s := range compound.File {
		if len(s.Path) == 0 && !s.FileInfo().IsDir() {
			root[strings.ToLower(s.Name)] = s
		}
	}
	if root["encryptedpackage"] != nil || root["encryptioninfo"] != nil {
		return "", errOfficeLocked
	}
	var short bool
	stream := func(name string, maxMiB int64) ([]byte, error) {
		s := root[strings.ToLower(name)]
		if s == nil {
			return nil, fmt.Errorf("OLE 缺少 %s 流", name)
		}
		if s.Size > maxMiB<<20 {
			return nil, fmt.Errorf("OLE %s 流超过 %d MiB 上限", name, maxMiB)
		}
		buf := make([]byte, s.Size)
		n, err := io.ReadFull(s, buf)
		if err != nil && n > 0 && root["worddocument"] != nil {
			short = true
			return buf[:n], nil
		}
		return buf, err
	}
	switch {
	case root["worddocument"] != nil:
		word, err := stream("WordDocument", 25)
		if err != nil {
			return "", err
		}
		if len(word) < 0x1aa || u16(word) != 0xa5ec {
			return "", errors.New("DOC 文件头无效或不是 Word 97–2003 格式")
		}
		flags := u16(word[10:])
		if flags&0x100 != 0 {
			return "", errOfficeLocked
		}
		table, err := stream(fmt.Sprintf("%dTable", (flags>>9)&1), 25)
		if err != nil {
			return "", err
		}
		return readWord(word, table, short, emit)
	case root["workbook"] != nil || root["book"] != nil:
		name := "Workbook"
		if root["workbook"] == nil {
			name = "Book"
		}
		data, err := stream(name, 32)
		if err != nil {
			return "", err
		}
		return "", readBIFF(data, emit)
	case root["powerpoint document"] != nil:
		user, err := stream("Current User", 1)
		if err != nil {
			return "", err
		}
		if len(user) < 20 {
			return "", errors.New("PPT 编辑记录不完整")
		}
		if u32(user[12:]) == 0xf3d1c4df {
			return "", errOfficeLocked
		}
		data, err := stream("PowerPoint Document", 64)
		if err != nil {
			return "", err
		}
		return readPPT(data, u32(user[16:]), emit)
	default:
		return "", errors.New("未找到可读取的 Office 主文档流")
	}
}

// Follow the FIB reference to CLX, never guess a text range from the raw stream.
// A damaged SummaryInformation sector has no bearing on these two streams.
func readWord(word, table []byte, partial bool, emit func(string, string) error) (string, error) {
	start, size := u32(word[0x1a2:]), u32(word[0x1a6:])
	if start+size > len(table) {
		return "", errors.New("DOC 文字片段表越界")
	}
	clx := table[start : start+size]
	for len(clx) >= 3 && clx[0] == 1 {
		n := 3 + u16(clx[1:])
		if n > len(clx) {
			return "", errors.New("DOC 文字片段表越界")
		}
		clx = clx[n:]
	}
	if len(clx) < 5 || clx[0] != 2 {
		return "", errors.New("DOC 缺少文字片段表")
	}
	size = u32(clx[1:])
	if size < 16 || size+5 > len(clx) || (size-4)%12 != 0 {
		return "", errors.New("DOC 文字片段表长度无效")
	}
	count := (size - 4) / 12
	positions, descriptors := clx[5:], clx[5+4*(count+1):]
	minOffset := max(0x1aa, u32(word[24:]))
	var text strings.Builder
	for i := 0; i < count; i++ {
		left, right := u32(positions[4*i:]), u32(positions[4*i+4:])
		if left >= right || (i == 0 && left != 0) {
			return "", errors.New("DOC 文字片段顺序无效")
		}
		ptr := u32(descriptors[8*i+2:])
		offset, width := ptr&0x3fffffff, 2
		if ptr&0x40000000 != 0 {
			offset /= 2
			width = 1
		}
		end := offset + width*(right-left)
		if offset < minOffset || end > len(word) {
			partial = true
			text.WriteByte('\n')
			continue
		}
		if right-left > 5<<20 {
			return "", errors.New("DOC 提取文字超过 5 MiB 上限")
		}
		var piece string
		if width == 2 {
			piece = wideText(word[offset:end])
		} else {
			piece = westernText(word[offset:end])
		}
		if strings.ContainsRune(piece, '\ufffd') {
			partial = true
			text.WriteByte('\n')
			continue
		}
		if text.Len()+len(piece) > 5<<20 {
			return "", errors.New("DOC 提取文字超过 5 MiB 上限")
		}
		text.WriteString(piece)
	}
	partial = partial || u32(positions[4*count:]) < u32(word[0x4c:])
	clean := strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\v', '\f', '\n':
			return '\n'
		case '\t', '\a':
			return ' '
		}
		if r < ' ' || r == '\ufeff' || (r >= 0xe000 && r <= 0xf8ff) {
			return -1
		}
		return r
	}, text.String())
	number := 0
	for line := range strings.SplitSeq(clean, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			number++
			if err := emit(fmt.Sprintf("第 %d 段", number), line); err != nil {
				return "", err
			}
		}
	}
	if partial {
		if number == 0 {
			return "", errors.New("DOC 文字片段损坏，未找到可确认的正文")
		}
		return "DOC 部分文字片段或 OLE 流不完整，仅保留已确认的文字", nil
	}
	return "", nil
}
