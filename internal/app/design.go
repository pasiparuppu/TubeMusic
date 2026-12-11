package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

// The shell's layout: a transport bar across the top of the content, sharing
// its row with the window buttons; a navigation pane that docks on wide
// windows and is a rail with an overlay on narrow ones; and lyrics and the
// queue in a pane along the right. In DIPs.
const (
	// transportBarHeight is MainPage_TransportBar_Height: pages pad their
	// tops by it and scroll under the bar, which blurs them.
	transportBarHeight = 64
	// paneWidth is NavigationOpenPaneWidth, and railWidth
	// NavigationClosedPaneWidth.
	paneWidth = 290
	railWidth = 48
	// sidePaneWidth is RightContentPaneWidth, the lyrics' and the queue's.
	sidePaneWidth = 360
	// dockSnap is NormalWindowSnapPoint: narrower, the pane shrinks to the
	// rail and opens over the content; dockSnapWithSidePane is the same
	// while the side pane shows.
	dockSnap             = 1325
	dockSnapWithSidePane = 1685
	// pageInset is how far a page's content sits in from its edges.
	pageInset = 40
	// Navigation rows (navRowHeight, in ui_kit.go, is 36): one every 40,
	// nested ones indented 30.
	navRowPitch     = 40
	navNestedIndent = 30
	// The transport's buttons, which touch, and the bar's toggles.
	transportButton   = 40
	chromeToggleWidth = 44
	chromeToggleH     = 32
	// lcdArt is the side of the cover in the now-playing display.
	lcdArt = 54
	// captionButtonsWidth is the room the window buttons take at the bar's
	// end (CaptionButtonsOcclusionBorder).
	captionButtonsWidth = 138
	// The page's title, in the type ramp's display step.
	typePageTitle = 34
)

// What the pane along the right shows.
const (
	sideNone = iota
	sideLyrics
	sideQueue
)

// The design's own colors:
// its text ramp, a little softer than Fluent's, and the backgrounds of the
// content area (ContentAreaBackgroundBrush: SolidBackgroundFillColor
// Quarternary in the light, Secondary in the dark), of the pane
// (PaneBackgroundBrush, SolidBackgroundFillColorTertiary) and of cards
// (CardBackgroundBrush, the same).
type designColors struct {
	textPrimary, textSecondary, textTertiary ui.Color
	content, pane, card                      ui.Color
	// lcd fills the now-playing display; separator edges it
	// (PrimarySeparatorBrush).
	lcd, separator ui.Color
	// hoverUI dims artwork under the pointer (HoverUIButtonBackgroundBrush).
	hoverUI ui.Color
}

var designDark = designColors{
	textPrimary:   argb("#D8FFFFFF"),
	textSecondary: argb("#83FFFFFF"),
	textTertiary:  argb("#3FFFFFFF"),
	content:       argb("#FF1C1C1C"),
	pane:          argb("#FF282828"),
	card:          argb("#FF282828"),
	lcd:           argb("#14FFFFFF"),
	separator:     argb("#15FFFFFF"),
	hoverUI:       argb("#66000000"),
}

var designLight = designColors{
	textPrimary:   argb("#D8000000"),
	textSecondary: argb("#7F000000"),
	textTertiary:  argb("#3F000000"),
	content:       argb("#FFFFFFFF"),
	pane:          argb("#FFF9F9F9"),
	card:          argb("#FFF9F9F9"),
	lcd:           argb("#D9F9F9F9"),
	separator:     argb("#0F000000"),
	hoverUI:       argb("#66000000"),
}

func designFor(dark bool) designColors {
	if dark {
		return designDark
	}
	return designLight
}

// acrylic is WinUI's acrylic as the design's BackDrop draws it: what is
// under the element blurs, and a tint of luminosity lies over it.
type acrylic struct {
	Blur float32
	Tint ui.Color
}

// PaintMaterial blurs what is under box, then tints it.
func (m acrylic) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	glass.Blur{Radius: m.Blur}.PaintMaterial(p, box, radii)
	p.FillRadii(box, radii, m.Tint)
}

// String describes the material, as the inspector shows it.
func (m acrylic) String() string { return fmt.Sprintf("acrylic(%g)", m.Blur) }

// barAcrylic is the transport bar's backdrop: a blur of 30 under the
// content area's color at 85% luminosity, tinted a tenth in the dark.
func barAcrylic(p palette) ui.Material {
	return acrylic{Blur: 30, Tint: p.design.content.Alpha(0.85)}
}

// paneAcrylic is AcrylicInAppFillColorDefault, under the side pane, the
// pane opened over the content and flyouts.
func paneAcrylic(p palette) ui.Material {
	if p.dark {
		return acrylic{Blur: 30, Tint: argb("#FF2C2C2C").Alpha(0.96)}
	}
	return acrylic{Blur: 30, Tint: argb("#FFFCFCFC").Alpha(0.85)}
}

// Motion, as WinUI's theme animations move.
var (
	// fluentDecelerate is the curve things come in on, and
	// fluentAccelerate the one they leave on.
	fluentDecelerate = ui.CubicBezier(0.1, 0.9, 0.2, 1)
	fluentAccelerate = ui.CubicBezier(0.7, 0, 1, 0.5)
	// fluentNormal is ControlNormalAnimationDuration.
	fluentNormal = ui.Animation{Duration: 250 * time.Millisecond, Ease: fluentDecelerate}
)

// entrance is EntranceThemeTransition, as a page or a track's title comes
// in: up from below, fading in.
func entrance(offset float32) ui.ElementTransition {
	return ui.ElementTransition{
		Duration: 333 * time.Millisecond,
		Ease:     fluentDecelerate,
		Enter:    &ui.Motion{Y: offset, Opacity: 0},
	}
}

// pageEntrance is EntranceNavigationTransitionInfo, as a page is navigated
// to.
var pageEntrance = entrance(40)
