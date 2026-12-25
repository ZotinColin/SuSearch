package winshell

import (
	"runtime"
	"testing"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

func TestShellRequestPreservesCallerApartment(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr := win.CoInitializeEx(nil, win.COINIT_MULTITHREADED); hr < 0 {
		t.Skipf("test thread already in a different apartment: 0x%08x", uint32(hr))
	}
	defer win.CoUninitialize()
	// Neither call should uninitialize the caller's MTA or reach the shell.
	for range 2 {
		if code := ShellRequest("file", `C:\`); uint32(code) != uint32(windows.RPC_E_CHANGED_MODE) {
			t.Fatalf("unexpected shell status: 0x%08x", uint32(code))
		}
	}
}
