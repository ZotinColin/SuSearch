package desktop

import "testing"

func TestMaximizedClientFitsWorkArea(t *testing.T) {
	// Include work areas left of and above the primary screen. Insets on
	// all four sides simulate taskbars on different monitor edges.
	for _, work := range []screenRect{
		{0, 0, 1920, 1032},
		{-2496, -180, 0, 1260},
		{120, -2112, 3960, 0},
		{1920, 120, 3792, 1200},
	} {
		for _, border := range []int32{0, 8, 10, 12, 14, 16} {
			frame := screenRect{work.Left - border, work.Top - border, work.Right + border, work.Bottom + border}
			if got := work.client(frame); got != work {
				t.Fatalf("frame %v, work %v: client %v", frame, work, got)
			}
		}
	}
	work := screenRect{-1920, 48, 0, 1080}
	frame := screenRect{-1928, 0, -1, 1088}
	if got := work.client(frame); got != (screenRect{-1920, 48, -1, 1080}) {
		t.Fatalf("client must not extend beyond the proposed frame: %v", got)
	}
}

func TestWindowDPIMove(t *testing.T) {
	large := screenRect{-3840, 0, 0, 2100}
	for _, dpi := range []int{96, 120, 144, 168, 192} {
		w, h := large.minimum(dpi)
		if w != int32((820*dpi+48)/96) || h != int32((510*dpi+48)/96) {
			t.Fatalf("minimum at %d DPI: %dx%d", dpi, w, h)
		}
		proposed := screenRect{-3710, 53, -1350, 1532}
		if got := large.fit(proposed, dpi); got != proposed {
			t.Fatalf("unexpected move: %v", got)
		}
	}
	small := screenRect{-1280, -720, 0, -96}
	w, h := small.minimum(192)
	if w != 1280 || h != 624 {
		t.Fatalf("minimum too large: %dx%d", w, h)
	}
	if got := small.fit(screenRect{-1250, -650, 1118, 838}, 192); got != small {
		t.Fatalf("window exceeds the smaller display: %v", got)
	}
}
