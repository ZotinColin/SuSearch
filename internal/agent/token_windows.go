package agent

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Protect only the random access key. The settings file never contains a
// usable bearer value, and copying it to a different account cannot enable MCP.
func NewToken() (string, error) {
	data := make([]byte, 32)
	rand.Read(data)
	defer clear(data)
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", errors.New("Windows 无法保存 MCP 访问令牌")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return base64.StdEncoding.EncodeToString(unsafe.Slice(out.Data, out.Size)), nil
}

func Token(saved string) (string, error) {
	invalid := errors.New("当前用户无法读取 MCP 令牌，请在设置中关闭再开启 MCP")
	if len(saved) > 8192 {
		return "", invalid
	}
	data, err := base64.StdEncoding.DecodeString(saved)
	if err != nil || len(data) == 0 {
		return "", invalid
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out) != nil {
		return "", invalid
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	plain := unsafe.Slice(out.Data, out.Size)
	defer clear(plain)
	if len(plain) != 32 {
		return "", invalid
	}
	return base64.RawURLEncoding.EncodeToString(plain), nil
}
