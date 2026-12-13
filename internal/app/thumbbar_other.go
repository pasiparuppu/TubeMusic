//go:build !windows

package app

import "github.com/egoist/mygo"

// thumbBar is Windows' alone: other systems have no thumbnail toolbar.
type thumbBar struct{}

func newThumbBar(*mygo.Window, func(thumbCmd)) *thumbBar { return nil }

func (*thumbBar) set(hasTrack, playing bool) {}
