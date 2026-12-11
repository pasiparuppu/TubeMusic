package app

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
)

// Icons drawn on a 24-point grid, in the color of the text, measured
// against the SF Symbols the design draws its FontIcons in: transport
// controls filled, the rest stroked with round caps and joins, Semibold
// unless a view asks for another weight.
//
// The design sizes a symbol by its font size. Measured in its font, a
// circle's ring is 0.0845 em thick at Regular, 0.1021 at Medium, 0.1208 at
// Semibold and 0.1392 at Bold, and the circle is about an em across. A
// circle here is r=9, so those weights are the strokes below, and a box of
// symbolSize(pt) draws an icon as large as the design's at pt.

// symbolWeight is the weight of a FontIcon's style: FontWeight Normal,
// Medium, SemiBold (the design's ChromeSymbolFontIconStyle) or Bold.
type symbolWeight int

const (
	symbolSemibold symbolWeight = iota
	symbolRegular
	symbolMedium
	symbolBold
)

// symbolStroke is the stroke on the 24-point grid that draws each weight.
var symbolStroke = [...]float32{
	symbolSemibold: 2.40,
	symbolRegular:  1.67,
	symbolMedium:   2.02,
	symbolBold:     2.78,
}

// symbolScale is how much larger than its font size the box is that draws
// a symbol as large as the design does: an em is 19.83 points of the
// grid.
const symbolScale = 1.21

// symbolSize is the box that draws an icon as the design's FontIcon of
// FontSize pt.
func symbolSize(pt float32) float32 { return pt * symbolScale }

// symbolLine is the height of a line of the design's symbol font, in
// ems (its ascent and descent, 0.952 and 0.241): what a FontIcon measures.
const symbolLine = 1.1934

// boxedPt is the font size a FontIcon draws at in a Viewbox h tall, which
// scales it to fit, whatever its FontSize: an AppBarButton's ContentViewbox
// (16), a NavigationViewItem's IconBox (20), a MenuFlyoutItem's IconRoot
// (16).
func boxedPt(h float32) float32 { return h / symbolLine }

// strokePaths are the paths of each stroked icon, to draw it again at
// another weight.
var strokePaths sync.Map // *ui.SVG → string

// weighted are the icons drawn at weights other than Semibold, each once.
var weighted sync.Map // weightedKey → *ui.SVG

type weightedKey struct {
	icon *ui.SVG
	w    symbolWeight
}

func strokeSVG(paths string, w symbolWeight) *ui.SVG {
	return ui.MustParseSVG([]byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="%.2f" stroke-linecap="round" stroke-linejoin="round">`, symbolStroke[w]) + paths + `</svg>`))
}

func strokeIcon(paths string) *ui.SVG {
	icon := strokeSVG(paths, symbolSemibold)
	strokePaths.Store(icon, paths)
	return icon
}

// atWeight is icon drawn at w; a filled icon has one weight.
func atWeight(icon *ui.SVG, w symbolWeight) *ui.SVG {
	if w == symbolSemibold {
		return icon
	}
	paths, ok := strokePaths.Load(icon)
	if !ok {
		return icon
	}
	k := weightedKey{icon, w}
	if got, ok := weighted.Load(k); ok {
		return got.(*ui.SVG)
	}
	got, _ := weighted.LoadOrStore(k, strokeSVG(paths.(string), w))
	return got.(*ui.SVG)
}

func fillIcon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">` + paths + `</svg>`))
}

var (
	iconPlay  = fillIcon(`<path d="M4.15 4.81V19.19C4.15 20.46 5.62 21.2 6.75 20.57L19.09 13.38C20.1 12.74 20.1 11.37 19.09 10.73L6.75 3.43C5.62 2.8 4.15 3.54 4.15 4.81z"/>`)
	iconPause = fillIcon(`<rect x="5.45" y="3.4" width="4.45" height="17.2" rx="1.68"/><rect x="14.1" y="3.4" width="4.45" height="17.2" rx="1.68"/>`)
	iconNext  = fillIcon(`<path d="M1 7.03V16.97C1 17.94 2.21 18.48 3.05 17.94L11.61 12.97C12.33 12.54 12.33 11.57 11.61 11.14L3.05 6.06C2.21 5.52 1 6.06 1 7.03z"/><path d="M11.85 7.03V16.97C11.85 17.94 13.05 18.48 13.9 17.94L22.46 12.97C23.18 12.54 23.18 11.57 22.46 11.14L13.9 6.06C13.05 5.52 11.85 6.06 11.85 7.03z"/>`)
	iconPrev  = fillIcon(`<g transform="matrix(-1 0 0 1 24 0)"><path d="M1 7.03V16.97C1 17.94 2.21 18.48 3.05 17.94L11.61 12.97C12.33 12.54 12.33 11.57 11.61 11.14L3.05 6.06C2.21 5.52 1 6.06 1 7.03z"/><path d="M11.85 7.03V16.97C11.85 17.94 13.05 18.48 13.9 17.94L22.46 12.97C23.18 12.54 23.18 11.57 22.46 11.14L13.9 6.06C13.05 5.52 11.85 6.06 11.85 7.03z"/></g>`)

	iconShuffle   = strokeIcon(`<path d="M1.3 17.1H4.27C6.17 17.1 7.84 16.28 8.91 14.96L13.9 9.04C14.97 7.72 16.64 6.9 18.54 6.9H22.7"/><path d="M1.3 6.9H4.27C6.17 6.9 7.84 7.72 8.91 9.04L9.86 10.16"/><path d="M12.95 13.84L13.9 14.96C14.97 16.28 16.64 17.1 18.54 17.1H22.7"/><path d="M19.35 3.55 22.7 6.9l-3.35 3.35"/><path d="M19.35 13.75 22.7 17.1l-3.35 3.35"/>`)
	iconRepeat    = strokeIcon(`<path d="M2.15 12v-1.5A3.5 3.5 0 0 1 5.65 7H21.85"/><path d="M18.5 3.65 21.85 7l-3.35 3.35"/><path d="M21.85 12v1.5a3.5 3.5 0 0 1-3.5 3.5H2.15"/><path d="M5.5 13.65 2.15 17l3.35 3.35"/>`)
	iconRepeat1   = strokeIcon(`<path d="M2.15 12v-1.5A3.5 3.5 0 0 1 5.65 7H21.85"/><path d="M18.5 3.65 21.85 7l-3.35 3.35"/><path d="M21.85 12v1.5a3.5 3.5 0 0 1-3.5 3.5H2.15"/><path d="M5.5 13.65 2.15 17l3.35 3.35"/><path d="M11 10.4l1.3-.9v5"/>`)
	iconVolume    = strokeIcon(`<path d="M1.45 9.5A1.5 1.5 0 0 1 2.95 8h2.6l4.4-3.4c.6-.5 1.5-.1 1.5.7v13.4c0 .8-.9 1.2-1.5.7L5.55 16H2.95a1.5 1.5 0 0 1-1.5-1.5z"/><path d="M15.95 8.5a4.63 4.63 0 0 1 0 7"/><path d="M19.55 5.8a7.91 7.91 0 0 1 0 12.4"/>`)
	iconVolumeLow = strokeIcon(`<path d="M3.95 9.5A1.5 1.5 0 0 1 5.45 8h2.6l4.4-3.4c.6-.5 1.5-.1 1.5.7v13.4c0 .8-.9 1.2-1.5.7L8.05 16H5.45a1.5 1.5 0 0 1-1.5-1.5z"/><path d="M18.45 8.5a4.63 4.63 0 0 1 0 7"/>`)
	iconMute      = strokeIcon(`<path d="M4.5 9.5A1.5 1.5 0 0 1 6 8h2.6l4.4-3.4c.6-.5 1.5-.1 1.5.7v13.4c0 .8-.9 1.2-1.5.7L8.6 16H6a1.5 1.5 0 0 1-1.5-1.5z"/><path d="M3.7 3.7l16.6 16.6"/>`)
	iconSearch    = strokeIcon(`<circle cx="10.53" cy="10.53" r="6.13"/><path d="M14.97 14.97L19.6 19.6"/>`)
	iconHome      = strokeIcon(`<path d="M3.73 11.33L12 4.4L20.27 11.33"/><path d="M6.15 9.44V17.8A1.8 1.8 0 0 0 7.95 19.6H16.05A1.8 1.8 0 0 0 17.85 17.8V9.44"/><path d="M10.2 19.6V15.55A1.8 1.8 0 0 1 13.8 15.55V19.6"/>`)
	iconCalendar  = strokeIcon(`<rect x="4.26" y="5.77" width="15.47" height="14.18" rx="3.01"/><path d="M4.26 10.07H19.74"/><path d="M8.13 4.05V7.49"/><path d="M15.87 4.05V7.49"/>`)
	iconAlbum     = strokeIcon(`<circle cx="12" cy="12" r="8.95"/><circle cx="12" cy="12" r="2.5"/>`)
	iconPlaylist  = strokeIcon(`<path d="M3.07 5.35H13.52"/><path d="M3.07 10.58H13.52"/><path d="M3.07 15.8H9.72"/><path d="M18.27 17.23V4.4C18.65 5.82 19.79 6.68 20.93 7.06"/><circle cx="15.89" cy="17.23" r="2.38" fill="currentColor"/>`)
	iconStar      = strokeIcon(`<path d="M12 4.4L14.26 9.69L19.99 10.21L15.66 13.99L16.94 19.6L12 16.65L7.06 19.6L8.34 13.99L4.01 10.21L9.74 9.69z"/>`)
	iconFolder    = strokeIcon(`<path d="M3.45 7.72V6.77A2.38 2.38 0 0 1 5.82 4.4H9.24C9.91 4.4 10.48 4.68 10.96 5.16L12.47 6.77H18.18A2.38 2.38 0 0 1 20.55 9.15V17.23A2.38 2.38 0 0 1 18.18 19.6H5.82A2.38 2.38 0 0 1 3.45 17.23z"/><path d="M3.45 9.62H20.55"/>`)
	iconCharts    = strokeIcon(`<path d="M4.87 19.6V13.9"/><path d="M9.62 19.6V8.2"/><path d="M14.38 19.6V11.05"/><path d="M19.12 19.6V4.4"/>`)
	iconQueue     = strokeIcon(`<rect x="3.71" y="4.4" width="6.45" height="6.45" rx="1.84"/><path d="M13.84 6.24H20.29"/><path d="M13.84 9.47H17.99"/><path d="M3.71 14.99H20.29"/><path d="M3.71 19.6H20.29"/>`)
	iconLyrics    = strokeIcon(`<path d="M5.43 2.75H18.57A3.28 3.18 0 0 1 21.85 5.93V14.93A3.28 3.18 0 0 1 18.57 18.11H11.78L7.84 21.08C7.29 21.5 6.53 21.08 6.53 20.44V18.11H5.43A3.28 3.18 0 0 1 2.15 14.93V5.93A3.28 3.18 0 0 1 5.43 2.75z"/><path d="M7.07 8.58H16.92"/><path d="M7.07 12.29H13.09"/>`)
	iconDown      = strokeIcon(`<path d="M4.4 8 12 16l7.6-8"/>`)
	iconBack      = strokeIcon(`<path d="M16 4.4 8 12l8 7.6"/>`)
	iconForward   = strokeIcon(`<path d="m8 4.4 8 7.6-8 7.6"/>`)
	iconNote      = strokeIcon(`<circle cx="9.86" cy="16.82" r="2.78"/><path d="M12.64 16.82V4.4C12.64 6.8 14.35 8 16.92 8.68"/>`)
	iconHeart     = strokeIcon(`<path d="M12 19.6C11.71 19.6 11.42 19.5 11.13 19.31C7.48 16.81 3.34 13.54 3.34 9.11C3.34 6.42 5.36 4.4 7.86 4.4C9.59 4.4 11.04 5.27 12 6.71C12.96 5.27 14.41 4.4 16.14 4.4C18.64 4.4 20.66 6.42 20.66 9.11C20.66 13.54 16.52 16.81 12.87 19.31C12.58 19.5 12.29 19.6 12 19.6z"/>`)
	iconHeartFill = fillIcon(`<path d="M12 20.8C11.67 20.8 11.34 20.68 11.01 20.46C6.85 17.57 2.14 13.78 2.14 8.65C2.14 5.54 4.44 3.2 7.29 3.2C9.26 3.2 10.91 4.21 12 5.87C13.09 4.21 14.74 3.2 16.71 3.2C19.56 3.2 21.86 5.54 21.86 8.65C21.86 13.78 17.15 17.57 12.99 20.46C12.66 20.68 12.33 20.8 12 20.8z"/>`)
	iconUser      = strokeIcon(`<circle cx="12" cy="7.59" r="3.19"/><path d="M6.99 19.6H17.01C17.83 19.6 18.46 18.87 18.28 18.05C17.55 15.41 15 13.68 12 13.68C9 13.68 6.45 15.41 5.72 18.05C5.54 18.87 6.17 19.6 6.99 19.6z"/>`)
	iconPodcast   = strokeIcon(`<rect x="9.2" y="4.4" width="5.6" height="9.2" rx="2.8"/><path d="M6.8 11.6A5.2 5.2 0 0 0 17.2 11.6"/><path d="M12 16.8V19.6"/>`)
)

var (
	iconRadio = strokeIcon(`<circle cx="12" cy="12" r="1.73" fill="currentColor"/><path d="M8.3 8.3A5.2 5.2 0 0 0 8.3 15.7"/><path d="M15.7 8.3A5.2 5.2 0 0 1 15.7 15.7"/><path d="M5.07 5.07A9.82 9.82 0 0 0 5.07 18.93"/><path d="M18.93 5.07A9.82 9.82 0 0 1 18.93 18.93"/>`)
	iconTrash = strokeIcon(`<path d="M4.82 7.36H19.18"/><path d="M9.47 7.36V6.09A1.69 1.69 0 0 1 11.16 4.4H12.84A1.69 1.69 0 0 1 14.53 6.09V7.36"/><path d="M6.51 7.36L7.27 17.74A2.11 2.11 0 0 0 9.38 19.6H14.62A2.11 2.11 0 0 0 16.73 17.74L17.49 7.36"/><path d="M10.31 10.73V16.22"/><path d="M13.69 10.73V16.22"/>`)
	iconPlus  = strokeIcon(`<path d="M12 4.95v14.1"/><path d="M4.95 12h14.1"/>`)
	iconCheck = strokeIcon(`<path d="M4.35 13.4 9.4 19.35 19.65 4.65"/>`)
	iconX     = strokeIcon(`<path d="m4.95 4.95 14.1 14.1"/><path d="m19.05 4.95-14.1 14.1"/>`)
	iconMore  = fillIcon(`<circle cx="4.7" cy="12" r="2.1"/><circle cx="12" cy="12" r="2.1"/><circle cx="19.3" cy="12" r="2.1"/>`)
)

// navIcon is the icon a source names for an entry of the sidebar.
func navIcon(name string) *ui.SVG {
	switch name {
	case "home":
		return iconHome
	case "album":
		return iconAlbum
	case "artist":
		return iconUser
	case "playlist":
		return iconPlaylist
	case "radio":
		return iconRadio
	case "podcast":
		return iconPodcast
	case "chart":
		return iconCharts
	case "calendar":
		return iconCalendar
	case "heart":
		return iconHeart
	case "search":
		return iconSearch
	case "star":
		return iconStar
	}
	return iconNote
}

var (
	iconUpDown   = strokeIcon(`<path d="M7.11 9.29 12 4.4l4.89 4.89"/><path d="M7.11 14.71 12 19.6l4.89-4.89"/>`)
	iconPlug     = strokeIcon(`<path d="M8.96 8.31H15.04A1.3 1.3 0 0 1 16.34 9.61V11.35A4.34 4.34 0 0 1 7.66 11.35V9.61A1.3 1.3 0 0 1 8.96 8.31z"/><path d="M9.83 8.31V4.4"/><path d="M14.17 8.31V4.4"/><path d="M12 15.69V19.6"/>`)
	iconLaptop   = strokeIcon(`<rect x="3.89" y="4.4" width="16.21" height="11.15" rx="2.03"/><path d="M2.37 19.6H21.63"/>`)
	iconDatabase = strokeIcon(`<ellipse cx="12" cy="6.93" rx="6.76" ry="2.53"/><path d="M5.24 6.93V17.07C5.24 18.5 8.28 19.6 12 19.6C15.72 19.6 18.76 18.5 18.76 17.07V6.93"/><path d="M5.24 12C5.24 13.44 8.28 14.53 12 14.53C15.72 14.53 18.76 13.44 18.76 12"/>`)
	iconFlask    = strokeIcon(`<path d="M9.39 4.4H14.61"/><path d="M10.26 4.4V9L6.18 16.47C5.4 17.86 6.35 19.6 8 19.6H16C17.65 19.6 18.6 17.86 17.82 16.47L13.74 9V4.4"/><path d="M7.83 13.95H16.17"/>`)
	iconRefresh  = strokeIcon(`<path d="M17.34 8.56A7.55 7.55 0 1 1 12 6.35"/><path d="M8.2 2.55 12 6.35l-3.8 3.8"/>`)
	iconSettings = strokeIcon(`<path d="M10.52 5.36L10.68 3.15A8.95 8.95 0 0 1 13.32 3.15L13.48 5.36A6.81 6.81 0 0 1 15.66 6.26L17.32 4.8A8.95 8.95 0 0 1 19.2 6.68L17.74 8.34A6.81 6.81 0 0 1 18.64 10.52L20.85 10.68A8.95 8.95 0 0 1 20.85 13.32L18.64 13.48A6.81 6.81 0 0 1 17.74 15.66L19.2 17.32A8.95 8.95 0 0 1 17.32 19.2L15.66 17.74A6.81 6.81 0 0 1 13.48 18.64L13.32 20.85A8.95 8.95 0 0 1 10.68 20.85L10.52 18.64A6.81 6.81 0 0 1 8.34 17.74L6.68 19.2A8.95 8.95 0 0 1 4.8 17.32L6.26 15.66A6.81 6.81 0 0 1 5.36 13.48L3.15 13.32A8.95 8.95 0 0 1 3.15 10.68L5.36 10.52A6.81 6.81 0 0 1 6.26 8.34L4.8 6.68A8.95 8.95 0 0 1 6.68 4.8L8.34 6.26A6.81 6.81 0 0 1 10.52 5.36z"/><circle cx="12" cy="12" r="2.92"/>`)
	iconGlobe    = strokeIcon(`<circle cx="12" cy="12" r="8.95"/><ellipse cx="12" cy="12" rx="4" ry="8.95"/><path d="M3.05 12h17.9"/>`)
	iconTerminal = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="3.5"/><path d="M7.5 8.8l3.2 3.2-3.2 3.2"/><path d="M13 15.2h3.5"/>`)
	iconSignOut  = strokeIcon(`<path d="M9.99 4.4H6.86A2.68 2.68 0 0 0 4.18 7.08V16.92A2.68 2.68 0 0 0 6.86 19.6H9.99"/><path d="M9.99 12H19.82"/><path d="M16.96 9.14L19.82 12L16.96 14.86"/>`)
)

// iconStarFill is star.fill, the favourite's star filled.
var iconStarFill = fillIcon(`<path d="M12 4.4L14.26 9.69L19.99 10.21L15.66 13.99L16.94 19.6L12 16.65L7.06 19.6L8.34 13.99L4.01 10.21L9.74 9.69z"/>`)
