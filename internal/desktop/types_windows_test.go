package desktop

import (
	"runtime"
	"testing"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/filetype"
)

func TestFileTypePicker(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("no DC")
	}
	defer win.DeleteDC(dc)
	hwnd := win.CreateWindowEx(0, str("STATIC"), nil, win.WS_POPUP, 0, 0, 480, 360, 0, 0, win.GetModuleHandle(nil), nil)
	if hwnd == 0 {
		t.Fatal("no test HWND")
	}
	defer win.DestroyWindow(hwnd)
	for _, size := range [][3]int{{820, 510, 96}, {700, 420, 120}, {1184, 744, 144}, {960, 540, 192}} {
		a := &window{hwnd: hwnd, canvas: canvas{dc: dc, dpi: size[2], fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}, width: size[0], height: size[1], prefs: preferences{IndexTypes: filetype.Default()}}
		saved := win.SaveDC(dc)
		a.changeSetting(4)
		if a.page != "filetypes" {
			t.Fatal(a.page)
		}
		for category, g := range filetype.Groups {
			a.typeAction("category", category)
			a.targets = nil
			a.drawFileTypes()
			if len(a.targets) != len(filetype.Groups)+len(g.Exts)+4 {
				t.Fatal(g.Name, len(a.targets))
			}
			for _, target := range a.targets {
				if target.y < 56 || target.x < 0 || target.y+target.h > a.height-bottom || target.x+target.w > a.width || target.h < 16 || a.hit(target.x+target.w/2, target.y+target.h/2) != target.id {
					t.Fatalf("size=%v target=%+v", size, target)
				}
			}
			selection := a.draft
			a.typeAction("groupcheck", 0)
			if selection == a.draft || a.prefs.IndexTypes != filetype.Default() {
				t.Fatal("toggle should update only the draft")
			}
			a.typeKey(win.VK_SPACE, false)
			if a.draft != selection {
				t.Fatal(g.Name)
			}
			a.typeAction("extension", 0)
			if a.draft.Enabled(g.Exts[0]) == selection.Enabled(g.Exts[0]) {
				t.Fatal(g.Name)
			}
			a.typeAction("resettypes", 0)
		}
		a.back()
		if a.page != "preferences" {
			t.Fatal(a.page)
		}
		win.RestoreDC(dc, saved)
		a.release()
	}
}
