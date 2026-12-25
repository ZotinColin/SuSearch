package main

import (
	"testing"
	"unsafe"
)

func TestNotifyIconLayout(t *testing.T) {
	data := (&window{hwnd: 42}).trayData()
	size, version, balloon := uint32(976), uintptr(816), uintptr(968)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		size, version, balloon = 956, 800, 952
	}
	if data.CbSize != size || unsafe.Offsetof(data.UVersion) != version ||
		unsafe.Offsetof(data.HBalloonIcon) != balloon || data.HWnd != 42 || data.UID != trayIconID {
		t.Fatalf("unexpected NOTIFYICONDATAW layout or identity: size %d", data.CbSize)
	}
}
