package desktop

import (
	"bytes"
	"embed"
	"image"
	"image/png"
	"strings"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/image/draw"
	"golang.org/x/sys/windows"
)

//go:embed icons/*.png
var art embed.FS

type color uint32

const (
	white  color = 0xffffff
	ink    color = 0x182846
	text   color = 0x394b65
	muted  color = 0x566984
	border color = 0xdbe2ef
	line   color = 0xe9eef6
	panel  color = 0xf6f8fc
	hover  color = 0xf0f3fa
	blue   color = 0x4255d9
	tint   color = 0xecf0ff
	green  color = 0x07966a
	amber  color = 0xb75a12
	red    color = 0xc73b4f
)

func (c color) rgb() win.COLORREF { return win.RGB(byte(c>>16), byte(c>>8), byte(c)) }
func str(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", " "))
	return p
}

var sendMessageW = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")

// EDIT may synchronously notify its parent and re-enter Go before returning.
// Convert at the LazyProc.Call boundary so the buffer escapes the movable
// goroutine stack and stays alive until Windows has finished using it.
func sendText(hwnd win.HWND, msg uint32, wp uintptr, p *uint16) uintptr {
	result, _, _ := sendMessageW.Call(uintptr(hwnd), uintptr(msg), wp, uintptr(unsafe.Pointer(p)))
	return result
}

type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool { return x >= r.x && y >= r.y && x < r.x+r.w && y < r.y+r.h }
func (r rect) inset(d int) rect       { return rect{r.x + d, r.y + d, r.w - 2*d, r.h - 2*d} }

type target struct {
	rect
	id string
}
type sprite struct {
	name  string
	size  int
	color color
}
type canvas struct {
	family   string
	textMode string
	dc       win.HDC
	iconDC   win.HDC
	dpi      int
	fonts    map[int]win.HFONT
	icons    map[sprite]win.HBITMAP
	brushes  map[color]win.HBRUSH
	targets  []target
	hot      string
}

var fillRect = windows.NewLazySystemDLL("user32.dll").NewProc("FillRect")

func screenFont(family string, height, weight int32, mode string) win.HFONT {
	// Leave smoothing to Windows by default. All modes request the same
	// outline font, with a negative em height in whole device pixels.
	f := win.LOGFONT{
		LfHeight: -height, LfWeight: weight, LfCharSet: win.DEFAULT_CHARSET,
		LfOutPrecision: win.OUT_OUTLINE_PRECIS, LfQuality: win.DEFAULT_QUALITY,
	}
	switch mode {
	case "cleartype":
		f.LfQuality = win.CLEARTYPE_QUALITY
	case "sharp":
		f.LfQuality = win.NONANTIALIASED_QUALITY
	}
	copy(f.LfFaceName[:], windows.StringToUTF16(family))
	return win.CreateFontIndirect(&f)
}

func chineseFont() string {
	dc := win.GetDC(0)
	defer win.ReleaseDC(0, dc)
	indices := windows.NewLazySystemDLL("gdi32.dll").NewProc("GetGlyphIndicesW")
	for _, family := range []string{"Microsoft YaHei UI", "Microsoft YaHei", "Noto Sans CJK SC"} {
		font := screenFont(family, 16, win.FW_NORMAL, "")
		if font == 0 {
			continue
		}
		old := win.SelectObject(dc, win.HGDIOBJ(font))
		var glyphs [2]uint16
		n, _, _ := indices.Call(uintptr(dc), uintptr(unsafe.Pointer(str("搜A"))), 2, uintptr(unsafe.Pointer(&glyphs[0])), 1)
		win.SelectObject(dc, old)
		win.DeleteObject(win.HGDIOBJ(font))
		if n == 2 && glyphs[0] != 0 && glyphs[0] != 0xffff && glyphs[1] != 0 && glyphs[1] != 0xffff {
			return family
		}
	}
	return "Segoe UI"
}

func (c *canvas) px(n int) int32 { return int32((n*c.dpi + 48) / 96) }
func (c *canvas) dp(n int32) int { return (int(n)*96 + c.dpi/2) / c.dpi }
func (c *canvas) box(r rect) win.RECT {
	return win.RECT{Left: c.px(r.x), Top: c.px(r.y), Right: c.px(r.x + r.w), Bottom: c.px(r.y + r.h)}
}
func releaseFonts(fonts map[int]win.HFONT) {
	for _, v := range fonts {
		win.DeleteObject(win.HGDIOBJ(v))
	}
}
func (c *canvas) releaseIcons() {
	if c.iconDC != 0 {
		win.DeleteDC(c.iconDC)
		c.iconDC = 0
	}
	for _, v := range c.icons {
		win.DeleteObject(win.HGDIOBJ(v))
	}
	clear(c.icons)
}
func (c *canvas) release() {
	releaseFonts(c.fonts)
	c.releaseIcons()
	for _, v := range c.brushes {
		win.DeleteObject(win.HGDIOBJ(v))
	}
}
func (c *canvas) font(size int) win.HFONT {
	if f := c.fonts[size]; f != 0 {
		return f
	}
	weight, height := int32(win.FW_NORMAL), size
	if size < 0 {
		weight, height = win.FW_BOLD, -size
	}
	if c.family == "" {
		c.family = chineseFont()
	}
	// Give dense strokes one more pixel at small sizes. At 125% and above
	// even the 11-DIP byline already has at least 14 pixels.
	pixels := c.px(height)
	if pixels < 14 {
		pixels++
	}
	font := screenFont(c.family, pixels, weight, c.textMode)
	c.fonts[size] = font
	return font
}
func (c *canvas) fill(r rect, radius int, bg color) {
	if r.w <= 0 || r.h <= 0 {
		return
	}
	c.fillPixels(c.box(r), radius, bg)
}
func (c *canvas) fillPixels(p win.RECT, radius int, bg color) {
	b := c.brushes[bg]
	if b == 0 {
		b = win.CreateBrushIndirect(&win.LOGBRUSH{LbColor: bg.rgb()})
		c.brushes[bg] = b
	}
	win.SelectObject(c.dc, win.HGDIOBJ(b))
	if radius == 0 {
		fillRect.Call(uintptr(c.dc), uintptr(unsafe.Pointer(&p)), uintptr(b))
	} else {
		d := c.px(2 * radius)
		win.RoundRect(c.dc, p.Left, p.Top, p.Right, p.Bottom, d, d)
	}
}
func (c *canvas) outline(r rect, radius int, bg, edge color) {
	c.fill(r, radius, edge)
	c.fill(r.inset(1), radius-1, bg)
}
func (c *canvas) width(s string, size int) int {
	if s == "" {
		return 0
	}
	win.SelectObject(c.dc, win.HGDIOBJ(c.font(size)))
	var out win.SIZE
	u := windows.StringToUTF16(strings.ReplaceAll(s, "\x00", " "))
	win.GetTextExtentPoint32(c.dc, &u[0], int32(len(u)-1), &out)
	return c.dp(out.CX)
}
func (c *canvas) label(r rect, s string, size int, fg color, align uint32) {
	if r.w <= 0 || s == "" {
		return
	}
	p := c.box(r)
	win.SelectObject(c.dc, win.HGDIOBJ(c.font(size)))
	win.SetTextColor(c.dc, fg.rgb())
	win.DrawTextEx(c.dc, str(s), -1, &p, win.DT_SINGLELINE|win.DT_VCENTER|win.DT_NOPREFIX|win.DT_END_ELLIPSIS|align, nil)
}
func (c *canvas) left(r rect, s string, size int, fg color)   { c.label(r, s, size, fg, 0) }
func (c *canvas) center(r rect, s string, size int, fg color) { c.label(r, s, size, fg, win.DT_CENTER) }
func (c *canvas) right(r rect, s string, size int, fg color)  { c.label(r, s, size, fg, win.DT_RIGHT) }
func (c *canvas) clip(r rect) func() {
	dc := c.dc
	saved := win.SaveDC(dc)
	if saved == 0 {
		return func() {}
	}
	p := c.box(r)
	win.IntersectClipRect(dc, p.Left, p.Top, p.Right, p.Bottom)
	return func() { win.RestoreDC(dc, saved) }
}

// Icons live in the PE image. Scale and premultiply once for each DPI and tint.
func (c *canvas) icon(name string, x, y, size int, fg color) {
	if name == "" {
		return
	}
	key := sprite{name, size, fg}
	bitmap := c.icons[key]
	h := c.px(size)
	w := h
	if name == "empty" {
		w = h * 4 / 3
	}
	if bitmap == 0 {
		data, err := art.ReadFile("icons/" + name + ".png")
		if err != nil {
			return
		}
		src, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		dst := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		var bits unsafe.Pointer
		hdr := win.BITMAPINFOHEADER{BiWidth: w, BiHeight: -h, BiPlanes: 1, BiBitCount: 32}
		hdr.BiSize = uint32(unsafe.Sizeof(hdr))
		bitmap = win.CreateDIBSection(c.dc, &hdr, 0, &bits, 0, 0)
		if bitmap == 0 {
			return
		}
		if bits == nil {
			win.DeleteObject(win.HGDIOBJ(bitmap))
			return
		}
		buf := unsafe.Slice((*byte)(bits), len(dst.Pix))
		for i := 0; i < len(buf); i += 4 {
			a := uint32(dst.Pix[i+3])
			buf[i+3] = byte(a)
			if fg != 0 {
				for j := 0; j < 3; j++ {
					buf[i+j] = byte(((uint32(fg) >> (j * 8)) & 255) * a / 255)
				}
			} else {
				buf[i] = dst.Pix[i+2]
				buf[i+1] = dst.Pix[i+1]
				buf[i+2] = dst.Pix[i]
			}
		}
		c.icons[key] = bitmap
	}
	// A result list draws many icons per paint. Share one source DC with
	// the bitmap cache and never leave a cached bitmap selected.
	if c.iconDC == 0 {
		c.iconDC = win.CreateCompatibleDC(c.dc)
		if c.iconDC == 0 {
			return
		}
	}
	old := win.SelectObject(c.iconDC, win.HGDIOBJ(bitmap))
	if old == 0 {
		return
	}
	win.AlphaBlend(c.dc, c.px(x), c.px(y), w, h, c.iconDC, 0, 0, w, h, win.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: 1})
	win.SelectObject(c.iconDC, old)
}
func (c *canvas) add(id string, r rect) { c.targets = append(c.targets, target{r, id}) }
func (c *canvas) hit(x, y int) string {
	for i := len(c.targets) - 1; i >= 0; i-- {
		if c.targets[i].contains(x, y) {
			return c.targets[i].id
		}
	}
	return ""
}

const (
	plain = iota
	outline
	primary
	selected
	danger
)

func (c *canvas) button(id string, r rect, icon, label string, style int) {
	c.add(id, r)
	over := id == c.hot
	fg := text
	size := 14
	if r.h < 32 {
		size = 13
	}
	switch style {
	case outline:
		bg, edge := white, border
		if over {
			bg = tint
			edge = 0xb4c0fc
			fg = blue
		}
		c.outline(r, 7, bg, edge)
	case primary:
		bg := blue
		fg = white
		if over {
			bg = 0x3345c6
		}
		c.fill(r, 7, bg)
	case selected:
		fg = blue
		c.fill(r, 6, tint)
	case danger:
		fg = red
		if over {
			c.fill(r, 6, 0xffedef)
		}
	default:
		if over {
			if id == "close" {
				fg = white
				c.fill(r, 6, red)
			} else {
				c.fill(r, 6, hover)
				fg = blue
			}
		}
	}
	if icon == "" {
		c.center(r, label, size, fg)
		return
	}
	glyph := 18
	if r.h < 32 {
		glyph = 16
	}
	if label == "" {
		c.icon(icon, r.x+(r.w-glyph)/2, r.y+(r.h-glyph)/2, glyph, fg)
		return
	}
	width := c.width(label, size)
	x := r.x + max(3, (r.w-width-glyph-6)/2)
	c.icon(icon, x, r.y+(r.h-glyph)/2, glyph, fg)
	c.left(rect{x + glyph + 6, r.y, r.x + r.w - x - glyph - 7, r.h}, label, size, fg)
}
func (c *canvas) mark(r rect, s string, size int, fg color, words []string) {
	if len(words) == 0 || s == "" || r.w <= 0 {
		c.left(r, s, size, fg)
		return
	}
	restore := c.clip(r)
	defer restore()
	lower := strings.ToLower(s)
	// Match without case, but measure the exact text drawn. A capital W and a
	// lowercase w need different advances. Keep both edges in physical pixels.
	p := c.box(rect{r.x, r.y + (r.h-20)/2, r.w, 20})
	var fit int32
	var advances []int32
	for _, word := range words {
		if word == "" {
			continue
		}
		index := 0
		for offset := 0; offset < len(lower); {
			n := strings.Index(lower[offset:], word)
			if n < 0 {
				break
			}
			n += offset
			if advances == nil {
				u := windows.StringToUTF16(strings.ReplaceAll(s, "\x00", " "))
				advances = make([]int32, len(u))
				var extent win.SIZE
				win.SelectObject(c.dc, win.HGDIOBJ(c.font(size)))
				if !win.GetTextExtentExPoint(c.dc, &u[0], int32(len(u)-1), p.Right-p.Left, &fit, &advances[1], &extent) {
					c.left(r, s, size, fg)
					return
				}
			}
			index += utf16Units(lower[offset:n])
			if index >= int(fit) {
				break
			}
			highlight := p
			highlight.Left = p.Left + advances[index] - c.px(1)
			index += utf16Units(word)
			highlight.Right = p.Left + advances[min(index, int(fit))] + c.px(2)
			c.fillPixels(highlight, 3, 0xffe6a0)
			offset = n + len(word)
		}
	}
	c.left(r, s, size, fg)
}

func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}
