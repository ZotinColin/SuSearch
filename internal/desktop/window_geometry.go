package desktop

// All coordinates here are signed physical pixels in the virtual desktop.
// The field order matches Win32 RECT for the platform-specific conversions.
type screenRect struct{ Left, Top, Right, Bottom int32 }

func (r screenRect) width() int32  { return r.Right - r.Left }
func (r screenRect) height() int32 { return r.Bottom - r.Top }

// A maximized WS_OVERLAPPEDWINDOW can extend past the usable desktop on
// every edge. Only remove the actual overhang, which varies with DPI and
// can be zero if the system has already fitted the window to the monitor.
func (work screenRect) client(frame screenRect) screenRect {
	r := screenRect{
		max(frame.Left, work.Left), max(frame.Top, work.Top),
		min(frame.Right, work.Right), min(frame.Bottom, work.Bottom),
	}
	if r.width() <= 0 || r.height() <= 0 {
		return frame
	}
	return r
}

func (work screenRect) minimum(dpi int) (int32, int32) {
	return min(int32((820*dpi+48)/96), work.width()), min(int32((510*dpi+48)/96), work.height())
}

// Keep the suggested placement unless its size would make part of the
// window inaccessible after moving to a smaller or higher-DPI display.
func (work screenRect) fit(frame screenRect, dpi int) screenRect {
	minW, minH := work.minimum(dpi)
	w := min(work.width(), max(minW, frame.width()))
	h := min(work.height(), max(minH, frame.height()))
	x := max(work.Left, min(frame.Left, work.Right-w))
	y := max(work.Top, min(frame.Top, work.Bottom-h))
	return screenRect{x, y, x + w, y + h}
}
