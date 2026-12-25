package doc

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/richardlehane/mscfb"
	"golang.org/x/net/html/charset"
)

// MS-OXMSG stores variable properties in __substg1.0_<id><type> streams.
// Retain stream handles, not attachment payloads or embedded messages.
type msgProps map[string]*mscfb.File

func outlook(f *os.File, emit emitUnit) error {
	ole, err := mscfb.New(f)
	if err != nil {
		return errors.New("MSG 邮件容器无效")
	}
	root := msgProps{}
	var recipients []msgProps
	var last string
	for _, stream := range ole.File {
		if stream.FileInfo().IsDir() || stream.Size <= 0 {
			continue
		}
		name := strings.ToLower(stream.Name)
		tag, isProp := strings.CutPrefix(name, "__substg1.0_")
		if len(stream.Path) == 0 {
			if isProp || name == "__properties_version1.0" {
				root[tag] = stream
			}
		} else if len(stream.Path) == 1 && isProp && strings.HasPrefix(strings.ToLower(stream.Path[0]), "__recip_version1.0_#") {
			if last != stream.Path[0] {
				last = stream.Path[0]
				recipients = append(recipients, msgProps{})
			}
			recipients[len(recipients)-1][tag] = stream
		}
	}
	if len(root) == 0 {
		return errors.New("未识别的 MSG 邮件")
	}
	ansi, internet := msgCharsets(root["__properties_version1.0"])
	field := func(props msgProps, label string, ids ...string) error {
		for _, id := range ids {
			data, enc, err := props.value(id, ansi, mailHeaderLimit)
			if err != nil {
				return err
			}
			if len(data) == 0 {
				continue
			}
			reader, err := mailReader(bytes.NewReader(data), enc, false)
			if err != nil {
				return err
			}
			value, err := io.ReadAll(reader)
			if err != nil {
				return err
			}
			if bytes.IndexByte(value, 0) >= 0 {
				return errBinary
			}
			return emit(label, strings.TrimSpace(string(value)))
		}
		return nil
	}
	for _, h := range []struct{ label, id string }{
		{"主题", "0037"}, {"发件人", "0c1a"}, {"收件人", "0e04"}, {"抄送", "0e03"},
	} {
		if err := field(root, h.label, h.id); err != nil {
			return err
		}
	}
	if err := field(root, "发件地址", "5d01", "0c1f"); err != nil {
		return err
	}
	for _, props := range recipients {
		if err := field(props, "收件地址", "39fe", "3003", "3001"); err != nil {
			return err
		}
	}
	for _, id := range []string{"1000", "1013"} {
		cp := ansi
		if id == "1013" && internet != "" {
			cp = internet
		}
		data, enc, err := root.value(id, cp, mailBodyLimit)
		if err != nil {
			return err
		}
		if len(data) > 0 {
			if found, err := mailBody(bytes.NewReader(data), enc, id == "1013", emit); found || err != nil {
				return err
			}
		}
	}
	if stream := root["10090102"]; stream != nil {
		return msgRTF(stream, emit)
	}
	return nil
}

func (props msgProps) value(id, ansi string, limit int) ([]byte, string, error) {
	for _, typ := range []string{"001f", "001e", "0102"} {
		if typ == "0102" && id != "1013" {
			continue
		}
		s := props[id+typ]
		if s == nil {
			continue
		}
		if s.Size > int64(limit) {
			if limit == mailBodyLimit {
				return nil, "", errMailLimit
			}
			return nil, "", errors.New("MSG 邮件属性超过大小上限")
		}
		raw := make([]byte, s.Size)
		if _, err := io.ReadFull(s, raw); err != nil {
			return nil, "", err
		}
		buf := bytes.TrimRight(raw, "\x00")
		if typ == "001f" || bytes.HasPrefix(raw, []byte("\xff\xfe")) {
			if len(raw)%2 != 0 {
				return nil, "", errBinary
			}
			return raw[:len(buf)+len(buf)%2], "utf-16le", nil
		}
		return buf, ansi, nil
	}
	return nil, "", nil
}

// The top-level property stream has a 32-byte header, then 16-byte entries.
// PidTagMessageCodepage applies to String8, PidTagInternetCodepage to HTML.
func msgCharsets(s *mscfb.File) (ansi, internet string) {
	if s == nil {
		return
	}
	data, _ := io.ReadAll(io.LimitReader(s, mailHeaderLimit))
	for i := 32; i+16 <= len(data); i += 16 {
		id := u32(data[i:])
		if id != 0x3ffd0003 && id != 0x3fde0003 {
			continue
		}
		cp := int(u32(data[i+8:]))
		name := map[int]string{65001: "utf-8", 936: "gbk", 54936: "gb18030", 950: "big5", 932: "shift_jis", 949: "euc-kr"}[cp]
		if name == "" {
			name = "windows-" + strconv.Itoa(cp)
			if enc, _ := charset.Lookup(name); enc == nil {
				continue
			}
		}
		if id == 0x3ffd0003 {
			ansi = name
		} else {
			internet = name
		}
	}
	return
}
