//go:build !windows

package app

import "github.com/egoist/mygo"

func setWindowTransitions(*mygo.Window, bool) {}

func restoreWindowTransitionsLater(*mygo.Window) {}

func windowPixelBounds(*mygo.Window) mygo.Rectangle { return mygo.Rectangle{} }
