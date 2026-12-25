package doc

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestMailEML(t *testing.T) {
	gb, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("上海验收"))
	encoded := base64.StdEncoding.EncodeToString(gb)
	data := strings.Join([]string{
		"Subject: =?gb2312?B?" + encoded + "?=", "From: =?UTF-8?Q?=E5=BC=A0=E4=B8=89?= <a@local>",
		"To: b@local", "Cc: c@local", "Content-Type: multipart/mixed; boundary=outer", "",
		"--outer", "Content-Type: text/plain", "Content-Disposition: attachment; filename=private.txt", "",
		"private", "--outer", "Content-Type: multipart/alternative; boundary=body", "",
		"--body", "Content-Type: text/plain; charset=gbk", "Content-Transfer-Encoding: base64", "", encoded,
		"--body", "Content-Type: text/html", "", "<p>重复内容</p>", "--body--",
		"--outer", "Content-Type: application/octet-stream", "", "secret", "--outer--",
	}, "\r\n")
	expectUnits(t, sample(t, "eml", []byte(data)), "主题|上海验收", "发件人|张三 <a@local>", "收件人|b@local", "抄送|c@local", "正文 · 第 1 行|上海验收")

	html := "Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"<html><head><title>skip</title></head><body><table><tr><td>A<b>&amp;B</b><table><td>=E4=B8=8A=E6=B5=B7</td></table></td></tr></table>" +
		"<script>hidden</script><style>hidden</style></body></html>"
	expectUnits(t, sample(t, "eml", []byte(html)), "正文 · 第 1 段|A&B", "正文 · 第 2 段|上海")
	expectUnits(t, sample(t, "eml", append([]byte("Subject: test\r\n\r\n"), gb...)), "主题|test", "正文 · 第 1 行|上海验收")
	// An unlabelled message can straddle the charset detection boundary.
	plain := strings.Repeat("A", 1023) + "上海"
	expectUnits(t, sample(t, "eml", []byte("Subject: test\r\n\r\n"+plain)), "主题|test", "正文 · 第 1 行|"+plain)
}

func TestMailInvalidAndCancel(t *testing.T) {
	for _, body := range []string{
		"Subject: " + strings.Repeat("a", mailHeaderLimit),
		"Subject: test\r\n\r\nbad\x00data",
		"Content-Type: multipart/mixed\r\n\r\n",
	} {
		if _, err := Extract(sample(t, "eml", []byte(body)), func(string, string) error { return nil }); err == nil {
			t.Fatal("expected error")
		}
	}
	stop := errors.New("stop")
	if _, err := Extract(sample(t, "eml", []byte("Content-Type: text/plain\r\n\r\na\nb")), func(string, string) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

// Replace the 4 KiB CFB fixture's entries with a subject, a message body,
// and a child stream in an attachment or recipient storage.
func msgSample(t *testing.T, tag string, value []byte) string {
	return sample(t, "msg", msgData(tag, value, "__attach_version1.0_#00000000", "1000001F", "附件误入"))
}

func msgData(tag string, value []byte, storage, child, name string) []byte {
	const sector = 4096
	b := append(sitDocument(sector, false, false), make([]byte, sector)...)
	dir := b[2*sector : 3*sector]
	for i, key := range []string{"__substg1.0_0037001F", "__substg1.0_" + tag, storage, "__substg1.0_" + child} {
		d := dir[(i+1)*128:]
		clear(d[:64])
		d[64] = byte(2 + copy(d, legacyUTF16(key)))
	}
	// Entry 3 is a storage, entry 4 is its child stream.
	dir[3*128+66] = 1
	binary.LittleEndian.PutUint32(dir[3*128+76:], 4)
	d := dir[4*128:]
	d[66] = 2
	for i := 68; i < 80; i++ {
		d[i] = 255
	}
	binary.LittleEndian.PutUint32(d[116:], 4)
	binary.LittleEndian.PutUint32(d[120:], sector)
	binary.LittleEndian.PutUint32(b[sector+16:], 0xfffffffe)
	clear(b[3*sector:])
	copy(b[3*sector:], legacyUTF16("季度总结"))
	copy(b[4*sector:], value)
	copy(b[5*sector:], legacyUTF16(name))
	return b
}

func TestMailMSG(t *testing.T) {
	gb, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("李明"))
	data := msgData("0C1A001E", gb, "__recip_version1.0_#00000000", "39FE001F", "a@local")
	expectUnits(t, sample(t, "msg", data), "主题|季度总结", "发件人|李明", "收件地址|a@local")
	expectUnits(t, msgSample(t, "1000001F", legacyUTF16("费用明细\r\n确认")), "主题|季度总结", "正文 · 第 1 行|费用明细", "正文 · 第 2 行|确认")
	expectUnits(t, msgSample(t, "10130102", []byte("<html><p>测试正文</p></html>")), "主题|季度总结", "正文 · 第 1 段|测试正文")
	// MS-OXRTFCP section 3.1.1.1 reference vector.
	rtfData, err := hex.DecodeString("2d0000002b0000004c5a4675f1c5c7a703000a007263706731323542320af32068656c090020627705b06c647d0a800fa0")
	if err != nil {
		t.Fatal(err)
	}
	expectUnits(t, msgSample(t, "10090102", rtfData), "主题|季度总结", "正文 · 第 1 段|hello world")
	rtfData[12] ^= 1
	if err := msgRTF(bytes.NewReader(rtfData), func(string, string) error { return nil }); err == nil {
		t.Fatal("accepted corrupt RTF")
	}
	binary.LittleEndian.PutUint32(rtfData[4:], mailBodyLimit+1)
	var units []string
	warning, err := Extract(msgSample(t, "10090102", rtfData), legacyUnits(&units))
	if err != nil || warning != errMailLimit.Error() || strings.Join(units, "") != "主题=季度总结" {
		t.Fatal(units, warning, err)
	}
}
