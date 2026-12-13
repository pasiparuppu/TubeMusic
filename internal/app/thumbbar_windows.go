//go:build windows

package app

import (
	"image"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/image/vector"
)

// The thumbnail toolbar (ITaskbarList3::ThumbBarAddButtons): Previous,
// Play or Pause, and Next under the window's thumbnail, as the pointer
// rests on its taskbar button. mygo offers none, so this talks to the
// shell itself, on the window's HWND, and listens to the window's messages
// through a subclass (SetWindowSubclass) for the clicks.
//
// Explorer makes the taskbar button as the window first shows, again as
// it shows after it was hidden (closing to the tray) and as Explorer
// restarts, each time sending TaskbarButtonCreated, and the buttons go with
// the old one: they're added anew then.

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modComctl32 = syscall.NewLazyDLL("comctl32.dll")

	procRegisterWindowMessageW = modUser32.NewProc("RegisterWindowMessageW")
	procCreateIconIndirect     = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon            = modUser32.NewProc("DestroyIcon")
	procGetDpiForWindow        = modUser32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi = modUser32.NewProc("GetSystemMetricsForDpi")
	procCreateDIBSection       = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap           = modGdi32.NewProc("CreateBitmap")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procCoInitializeEx         = modOle32.NewProc("CoInitializeEx")
	procCoCreateInstance       = modOle32.NewProc("CoCreateInstance")
	procSetWindowSubclass      = modComctl32.NewProc("SetWindowSubclass")
	procRemoveWindowSubclass   = modComctl32.NewProc("RemoveWindowSubclass")
	procDefSubclassProc        = modComctl32.NewProc("DefSubclassProc")
	thumbSubclassProc          uintptr                   // thumbWndProc, made on first use
	thumbBarOf                 = map[uintptr]*thumbBar{} // by HWND, for thumbWndProc
	wmTaskbarButtonCreated     uintptr
)

type winGUID struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

var (
	clsidTaskbarList = winGUID{0x56FDF344, 0xFD6D, 0x11D0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidITaskbarList3 = winGUID{0xEA1AFB91, 0x9E28, 0x4B86, [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
)

const (
	// ITaskbarList3's methods, by their place in its vtable.
	tlRelease               = 2
	tlHrInit                = 3
	tlThumbBarAddButtons    = 15
	tlThumbBarUpdateButtons = 16

	thbIcon    = 0x2 // THB_ICON
	thbTooltip = 0x4 // THB_TOOLTIP
	thbFlags   = 0x8 // THB_FLAGS

	thbfEnabled  = 0x0 // THBF_ENABLED
	thbfDisabled = 0x1 // THBF_DISABLED

	thbnClicked = 0x1800 // THBN_CLICKED, the high word of WM_COMMAND's wParam

	wmCommand       = 0x0111
	wmSettingChange = 0x001A
	wmDpiChanged    = 0x02E0
	wmNCDestroy     = 0x0082

	smCxSmIcon = 49

	// thumbID0 is the command ID of the first button, out of the way of
	// the menus' IDs.
	thumbID0     = 0x7B00
	thumbSubclID = 0x7B00
)

// thumbButton is THUMBBUTTON.
type thumbButton struct {
	Mask   uint32
	ID     uint32
	Bitmap uint32
	Icon   uintptr
	Tip    [260]uint16
	Flags  uint32
}

type thumbBar struct {
	win   *mygo.Window
	hwnd  uintptr
	tl    uintptr // ITaskbarList3
	click func(thumbCmd)

	hasTrack, playing bool
	light             bool       // the taskbar's light theme, which wants dark glyphs
	icons             [4]uintptr // previous, play, pause, next
	iconSize          int

	// btns live with the thumbBar, on the heap, for the shell to read.
	btns [3]thumbButton
}

const (
	glyphPrev = iota
	glyphPlay
	glyphPause
	glyphNext
)

func newThumbBar(win *mygo.Window, click func(thumbCmd)) *thumbBar {
	hwnd := win.NativeHandle()
	if hwnd == 0 || procSetWindowSubclass.Find() != nil {
		return nil
	}
	procCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED: mygo's already, on the main thread
	var tl uintptr
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidITaskbarList3)), uintptr(unsafe.Pointer(&tl)))
	if int32(hr) < 0 || tl == 0 {
		return nil
	}
	if r, _, _ := syscall.SyscallN(vtable(tl, tlHrInit), tl); int32(r) < 0 {
		syscall.SyscallN(vtable(tl, tlRelease), tl)
		return nil
	}
	if wmTaskbarButtonCreated == 0 {
		name, _ := syscall.UTF16PtrFromString("TaskbarButtonCreated")
		wmTaskbarButtonCreated, _, _ = procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(name)))
	}
	if thumbSubclassProc == 0 {
		thumbSubclassProc = syscall.NewCallback(thumbWndProc)
	}
	t := &thumbBar{win: win, hwnd: hwnd, tl: tl, click: click, light: taskbarIsLight()}
	thumbBarOf[hwnd] = t
	procSetWindowSubclass.Call(hwnd, thumbSubclassProc, thumbSubclID, 0)
	t.makeIcons()
	// The button may be there already, the window having shown; if not,
	// TaskbarButtonCreated adds them.
	t.add()
	return t
}

// set shows Play or Pause, and greys the buttons out with nothing to play.
func (t *thumbBar) set(hasTrack, playing bool) {
	if t == nil || t.hasTrack == hasTrack && t.playing == playing {
		return
	}
	t.hasTrack, t.playing = hasTrack, playing
	t.update()
}

// fill writes the buttons as they now are into btns.
func (t *thumbBar) fill() {
	flags := uint32(thbfEnabled)
	if !t.hasTrack {
		flags = thbfDisabled
	}
	middle, middleTip := glyphPlay, T("Play")
	if t.playing {
		middle, middleTip = glyphPause, T("Pause")
	}
	for i, b := range []struct {
		icon int
		tip  string
	}{{glyphPrev, T("Previous")}, {middle, middleTip}, {glyphNext, T("Next")}} {
		btn := &t.btns[i]
		*btn = thumbButton{Mask: thbIcon | thbTooltip | thbFlags, ID: uint32(thumbID0 + i), Icon: t.icons[b.icon], Flags: flags}
		tip, _ := syscall.UTF16FromString(b.tip)
		copy(btn.Tip[:len(btn.Tip)-1], tip)
	}
}

// add adds the buttons to the taskbar button, or changes them if they're
// there: a taskbar button takes its buttons once.
func (t *thumbBar) add() {
	t.fill()
	r, _, _ := syscall.SyscallN(vtable(t.tl, tlThumbBarAddButtons), t.tl, t.hwnd, uintptr(len(t.btns)), uintptr(unsafe.Pointer(&t.btns[0])))
	if int32(r) < 0 {
		t.update()
	}
}

func (t *thumbBar) update() {
	t.fill()
	syscall.SyscallN(vtable(t.tl, tlThumbBarUpdateButtons), t.tl, t.hwnd, uintptr(len(t.btns)), uintptr(unsafe.Pointer(&t.btns[0])))
}

// destroy lets go of the window, as it goes.
func (t *thumbBar) destroy() {
	procRemoveWindowSubclass.Call(t.hwnd, thumbSubclassProc, thumbSubclID)
	delete(thumbBarOf, t.hwnd)
	t.freeIcons()
	syscall.SyscallN(vtable(t.tl, tlRelease), t.tl)
	t.tl = 0
}

func thumbWndProc(hwnd, msg, wp, lp, _, _ uintptr) uintptr {
	t := thumbBarOf[hwnd]
	if t != nil {
		switch {
		case msg == wmTaskbarButtonCreated && msg != 0:
			t.add()
		case msg == wmCommand && wp>>16&0xFFFF == thbnClicked:
			if id := int(wp & 0xFFFF); id >= thumbID0 && id < thumbID0+3 {
				t.click(thumbCmd(id - thumbID0))
				return 0
			}
		case msg == wmSettingChange && lp != 0 && utf16PtrToString(lp) == "ImmersiveColorSet",
			msg == wmDpiChanged:
			// The taskbar went light or dark, or the window to a screen of
			// another scale: glyphs to suit.
			if light := taskbarIsLight(); light != t.light || msg == wmDpiChanged {
				t.light = light
				old := t.icons
				t.icons = [4]uintptr{}
				t.makeIcons()
				t.update()
				for _, icon := range old {
					if icon != 0 {
						procDestroyIcon.Call(icon)
					}
				}
			}
		case msg == wmNCDestroy:
			r, _, _ := procDefSubclassProc.Call(hwnd, msg, wp, lp)
			t.destroy()
			return r
		}
	}
	r, _, _ := procDefSubclassProc.Call(hwnd, msg, wp, lp)
	return r
}

// vtable returns a COM object's method by its place.
func vtable(obj uintptr, i int) uintptr {
	// obj is the shell's, outside Go's heap: read as a pointer, not converted.
	vt := **(**unsafe.Pointer)(unsafe.Pointer(&obj))
	return *(*uintptr)(unsafe.Add(vt, i*int(unsafe.Sizeof(uintptr(0)))))
}

func utf16PtrToString(p uintptr) string {
	var s []uint16
	for ptr := *(*unsafe.Pointer)(unsafe.Pointer(&p)); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 || len(s) > 256 {
			break
		}
		s = append(s, c)
	}
	return syscall.UTF16ToString(s)
}

// taskbarIsLight tells whether the taskbar, and the thumbnails over it,
// are light (Settings > Personalization > Colors > Windows mode).
func taskbarIsLight() bool {
	path, _ := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`)
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, path, 0, syscall.KEY_READ, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	name, _ := syscall.UTF16PtrFromString("SystemUsesLightTheme")
	var v, typ uint32
	n := uint32(4)
	if syscall.RegQueryValueEx(key, name, nil, &typ, (*byte)(unsafe.Pointer(&v)), &n) != nil {
		return false
	}
	return v != 0
}

// makeIcons draws the buttons' glyphs at the window's small icon size.
func (t *thumbBar) makeIcons() {
	size := 16
	if procGetDpiForWindow.Find() == nil && procGetSystemMetricsForDpi.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(t.hwnd); dpi != 0 {
			if n, _, _ := procGetSystemMetricsForDpi.Call(smCxSmIcon, dpi); n != 0 {
				size = int(n)
			}
		}
	}
	t.iconSize = size
	shade := byte(0xFF)
	if t.light {
		shade = 0x1C
	}
	for i := range t.icons {
		t.icons[i] = makeIcon(drawGlyph(i, size), shade)
	}
}

func (t *thumbBar) freeIcons() {
	for i, icon := range t.icons {
		if icon != 0 {
			procDestroyIcon.Call(icon)
		}
		t.icons[i] = 0
	}
}

// drawGlyph draws a glyph of the transport, as the player bar's: in a
// square of size pixels, its coverage.
func drawGlyph(which, size int) *image.Alpha {
	s := float32(size)
	z := vector.NewRasterizer(size, size)
	poly := func(pts ...float32) {
		z.MoveTo(pts[0]*s, pts[1]*s)
		for i := 2; i < len(pts); i += 2 {
			z.LineTo(pts[i]*s, pts[i+1]*s)
		}
		z.ClosePath()
	}
	rect := func(x0, y0, x1, y1 float32) { poly(x0, y0, x1, y0, x1, y1, x0, y1) }
	switch which {
	case glyphPlay:
		poly(0.27, 0.16, 0.85, 0.5, 0.27, 0.84)
	case glyphPause:
		rect(0.24, 0.17, 0.42, 0.83)
		rect(0.58, 0.17, 0.76, 0.83)
	case glyphNext:
		poly(0.16, 0.2, 0.64, 0.5, 0.16, 0.8)
		rect(0.68, 0.2, 0.82, 0.8)
	case glyphPrev:
		poly(0.84, 0.2, 0.36, 0.5, 0.84, 0.8)
		rect(0.18, 0.2, 0.32, 0.8)
	}
	dst := image.NewAlpha(image.Rect(0, 0, size, size))
	z.Draw(dst, dst.Bounds(), image.Opaque, image.Point{})
	return dst
}

type bitmapInfo struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [1]uint32
}

type iconInfo struct {
	FIcon       int32
	XHot, YHot  uint32
	Mask, Color uintptr
}

// makeIcon makes an HICON of a glyph's coverage, in a grey of shade.
func makeIcon(glyph *image.Alpha, shade byte) uintptr {
	w, h := glyph.Rect.Dx(), glyph.Rect.Dy()
	bi := bitmapInfo{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32} // top-down, BI_RGB
	bi.Size = 40
	var bits unsafe.Pointer
	color, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(color)
	px := unsafe.Slice((*byte)(bits), w*h*4)
	for y := range h {
		for x := range w {
			a := glyph.Pix[y*glyph.Stride+x]
			i := (y*w + x) * 4
			px[i], px[i+1], px[i+2], px[i+3] = shade, shade, shade, a // BGRA, straight alpha
		}
	}
	mask, _, _ := procCreateBitmap.Call(uintptr(w), uintptr(h), 1, 1, 0)
	if mask == 0 {
		return 0
	}
	defer procDeleteObject.Call(mask)
	ii := iconInfo{FIcon: 1, Mask: mask, Color: color}
	icon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return icon
}
