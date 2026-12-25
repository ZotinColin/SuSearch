package desktop

import (
	"runtime"
	"strings"
	"testing"

	"github.com/lxn/win"
	"github.com/wlyzqm/SuSearch/internal/index"
)

func TestStatusbarRowClipping(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("cannot create a memory DC")
	}
	defer win.DeleteDC(dc)
	for _, dpi := range []int{96, 120, 144, 192} {
		a := window{canvas: canvas{dc: dc, dpi: dpi, fonts: map[int]win.HFONT{}, icons: map[sprite]win.HBITMAP{}, brushes: map[color]win.HBRUSH{}}, width: 900}
		a.hits = make([]index.Hit, 18)
		saved := win.SaveDC(dc)
		for _, height := range []int{510, 539, 697, 720, 744} {
			a.height = height
			a.targets = nil
			a.list()
			a.statusbar()
			if a.hit(30, 117) != "row:0" {
				t.Fatal("no first row")
			}
			for y := height - bottom; y < height; y++ {
				for _, x := range []int{21, 170, 405, 568} {
					if id := a.hit(x, y); strings.HasPrefix(id, "row:") {
						t.Fatalf("DPI %d, height %d: %d,%d hits %s", dpi, height, x, y, id)
					}
				}
			}
			if a.hit(a.width-44, height-18) != "preferences" {
				t.Fatal("settings button unclickable")
			}
		}
		win.RestoreDC(dc, saved)
		a.release()
	}
}
