//go:build windows

package app

import (
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
)

var (
	modDwmapi                 = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")
	procGetWindowRect         = modUser32.NewProc("GetWindowRect")
)

const (
	// dwmwaTransitionsForceDisabled disables DWM show/maximize transition
	// animations while set to 1, so a window restored maximized appears at its
	// final size instead of visibly growing from its normal bounds.
	dwmwaTransitionsForceDisabled = 3
	// transitionsRestoreDelay waits past mygo's DirectComposition reveal
	// window (revealMost ~67ms) before re-enabling normal DWM animations.
	transitionsRestoreDelay = 150 * time.Millisecond
)

type win32Rect struct {
	Left, Top, Right, Bottom int32
}

// setWindowTransitions enables or disables DWM transition animations for w.
func setWindowTransitions(w *mygo.Window, enabled bool) {
	if w == nil || w.IsDestroyed() || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	hwnd := w.NativeHandle()
	if hwnd == 0 {
		return
	}
	var disable int32
	if !enabled {
		disable = 1
	}
	procDwmSetWindowAttribute.Call(hwnd, dwmwaTransitionsForceDisabled, uintptr(unsafe.Pointer(&disable)), unsafe.Sizeof(disable))
}

// restoreWindowTransitionsLater re-enables DWM transition animations after the
// window's initial frame has revealed.
func restoreWindowTransitionsLater(w *mygo.Window) {
	if w == nil {
		return
	}
	time.AfterFunc(transitionsRestoreDelay, func() {
		mygo.RunOnMain(func() {
			setWindowTransitions(w, true)
		})
	})
}

// windowPixelBounds returns w's outer bounds in physical screen pixels,
// matching mygo's Windows WindowStateBounds for mixed-DPI displays.
func windowPixelBounds(w *mygo.Window) mygo.Rectangle {
	if w == nil || w.IsDestroyed() || procGetWindowRect.Find() != nil {
		return mygo.Rectangle{}
	}
	hwnd := w.NativeHandle()
	if hwnd == 0 {
		return mygo.Rectangle{}
	}
	var r win32Rect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ok == 0 {
		return mygo.Rectangle{}
	}
	return mygo.Rectangle{
		X:      int(r.Left),
		Y:      int(r.Top),
		Width:  int(r.Right - r.Left),
		Height: int(r.Bottom - r.Top),
	}
}
