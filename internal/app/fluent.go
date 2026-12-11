package app

import "github.com/egoist/mygo/ui"

// The colors of Windows 11's Fluent design, as WinUI 3's theme resources
// give them, for the dark and the light appearance, where the design
// puts its own in their place: its text ramp
// (TextFillColorPrimary … Tertiary), its accent, and the text on the
// accent (TextOnAccentFillColorPrimary and Secondary), white in both.
type fluentColors struct {
	textPrimary, textSecondary, textTertiary ui.Color
	textOnAccent                             ui.Color
	controlFill, controlFillHover            ui.Color
	controlFillPressed                       ui.Color
	controlStroke                            ui.Color
	subtleSecondary, subtleTertiary          ui.Color
	divider                                  ui.Color
	solidBase, solidTertiary                 ui.Color
	focusOuter                               ui.Color
	critical, caution, success               ui.Color
	// flyoutFill is what AcrylicInAppFillColorDefault falls back to
	// where no acrylic shows, under menus and popovers edged with
	// flyoutStroke; surfaceStroke edges dialogs.
	flyoutFill, flyoutStroke, surfaceStroke ui.Color
	// shadow is the key shadow of Fluent's elevation: 14% black in the
	// light, 26% in the dark.
	shadow ui.Color
	// cardStroke edges cards and the page's layer; layerAlt is the top of
	// a dialog, over solidBase at its foot.
	cardStroke, layerAlt ui.Color
	// controlStrongFill is the rail of sliders and the track of progress;
	// controlStrongStroke edges a switch that's off and the foot of fields;
	// controlAltSecondary … controlAltQuarternary fill a switch that's off,
	// as it rests, is hovered and is pressed, the last also pictures of
	// people.
	controlStrongFill, controlStrongStroke                         ui.Color
	controlAltSecondary, controlAltTertiary, controlAltQuarternary ui.Color
	// inputActive fills a field with the focus. controlStrokeSecondary is
	// the edge of a button's elevation, at its top in the dark and its foot
	// in the light; onAccentStroke and onAccentStrokeSecondary are an accent
	// button's, whose edge is at its foot.
	inputActive, controlStrokeSecondary     ui.Color
	onAccentStroke, onAccentStrokeSecondary ui.Color
	// textOnAccentSecondary is an accent button's label as it's pressed.
	textOnAccentSecondary ui.Color
	// cardFill fills cards, as the settings' rows.
	cardFill ui.Color
	// controlSolidFill is the disc of a slider's thumb.
	controlSolidFill ui.Color
	// What disabled controls take: their text, an accent fill, the edge of
	// a switch that's off, and the knob of one that's on.
	textDisabled, accentDisabled, strongStrokeDisabled, textOnAccentDisabled ui.Color
	controlFillDisabled                                                      ui.Color
	// The design's own accent, which
	// it puts in place of the system's (it maps SystemAccentColor
	// and its shades onto it): accent is AccentColor, which fills accent
	// controls (AccentFillColorDefault) and colors accent text and links
	// (AccentTextFillColorPrimary); accentHover (AccentHoverColor) is
	// AccentFillColorSecondary, as they're hovered, and accentPressed
	// (AccentPressedColor) AccentFillColorTertiary, as they're pressed;
	// accentDeepPressed is AccentDeepPressedColor. accentDisabled above is
	// AccentDisabledColor, the accent at 35%.
	accent, accentHover, accentPressed, accentDeepPressed ui.Color
	// The design's other accents: SecondaryAccentColor, a green, and
	// TertiaryAccentColor, a yellow, and DestructiveAccentColor, a red.
	accentSecondary, accentTertiary, destructive ui.Color
}

// Fluent's corner radii: ControlCornerRadius for buttons, rows, fields and
// small covers, OverlayCornerRadius for cards, artwork, popovers and
// dialogs.
const (
	radiusControl = 4
	radiusOverlay = 8
)

// Fluent's type ramp, in DIPs, and the two weights it uses.
const (
	typeCaption    = 12
	typeBody       = 14
	typeBodyLarge  = 18
	typeSubtitle   = 20
	typeTitle      = 28
	typeTitleLarge = 40
	typeDisplay    = 68

	weightRegular  = 400
	weightSemibold = 600
)

// fluentSmoke dims the window behind a dialog, SmokeFillColorDefault.
var fluentSmoke = argb("#4D000000")

var fluentDark = fluentColors{
	textPrimary:             argb("#D8FFFFFF"),
	textSecondary:           argb("#83FFFFFF"),
	textTertiary:            argb("#3FFFFFFF"),
	textOnAccent:            argb("#FFFFFFFF"),
	controlFill:             argb("#0FFFFFFF"),
	controlFillHover:        argb("#15FFFFFF"),
	controlFillPressed:      argb("#08FFFFFF"),
	controlStroke:           argb("#12FFFFFF"),
	subtleSecondary:         argb("#0FFFFFFF"),
	subtleTertiary:          argb("#0AFFFFFF"),
	divider:                 argb("#15FFFFFF"),
	solidBase:               argb("#FF202020"),
	solidTertiary:           argb("#FF282828"),
	focusOuter:              argb("#FFFFFFFF"),
	critical:                argb("#FFFF99A4"),
	caution:                 argb("#FFFCE100"),
	success:                 argb("#FF6CCB5F"),
	flyoutFill:              argb("#FF2C2C2C"),
	flyoutStroke:            argb("#33000000"),
	surfaceStroke:           argb("#66757575"),
	shadow:                  argb("#42000000"),
	cardStroke:              argb("#19000000"),
	layerAlt:                argb("#0DFFFFFF"),
	controlStrongFill:       argb("#8BFFFFFF"),
	controlStrongStroke:     argb("#8BFFFFFF"),
	controlAltSecondary:     argb("#19000000"),
	controlAltTertiary:      argb("#0BFFFFFF"),
	controlAltQuarternary:   argb("#12FFFFFF"),
	inputActive:             argb("#B31E1E1E"),
	controlStrokeSecondary:  argb("#18FFFFFF"),
	onAccentStroke:          argb("#14FFFFFF"),
	onAccentStrokeSecondary: argb("#23000000"),
	textOnAccentSecondary:   argb("#80FFFFFF"),
	cardFill:                argb("#0DFFFFFF"),
	controlSolidFill:        argb("#FF454545"),
	textDisabled:            argb("#5DFFFFFF"),
	accentDisabled:          argb("#590091FF"),
	strongStrokeDisabled:    argb("#28FFFFFF"),
	textOnAccentDisabled:    argb("#87FFFFFF"),
	controlFillDisabled:     argb("#0BFFFFFF"),
	accent:                  argb("#FF0091FF"),
	accentHover:             argb("#FF5CB8FF"),
	accentPressed:           argb("#FF1F9EFF"),
	accentDeepPressed:       argb("#FF3DABFF"),
	accentSecondary:         argb("#FF30D158"),
	accentTertiary:          argb("#FFFFD600"),
	destructive:             argb("#FFFF4245"),
}

var fluentLight = fluentColors{
	textPrimary:             argb("#D8000000"),
	textSecondary:           argb("#7F000000"),
	textTertiary:            argb("#3F000000"),
	textOnAccent:            argb("#FFFFFFFF"),
	controlFill:             argb("#B3FFFFFF"),
	controlFillHover:        argb("#80F9F9F9"),
	controlFillPressed:      argb("#4DF9F9F9"),
	controlStroke:           argb("#0F000000"),
	subtleSecondary:         argb("#09000000"),
	subtleTertiary:          argb("#06000000"),
	divider:                 argb("#0F000000"),
	solidBase:               argb("#FFF3F3F3"),
	solidTertiary:           argb("#FFF9F9F9"),
	focusOuter:              argb("#E4000000"),
	critical:                argb("#FFC42B1C"),
	caution:                 argb("#FF9D5D00"),
	success:                 argb("#FF0F7B0F"),
	flyoutFill:              argb("#FFFCFCFC"),
	flyoutStroke:            argb("#0F000000"),
	surfaceStroke:           argb("#66757575"),
	shadow:                  argb("#24000000"),
	cardStroke:              argb("#0F000000"),
	layerAlt:                argb("#FFFFFFFF"),
	controlStrongFill:       argb("#72000000"),
	controlStrongStroke:     argb("#72000000"),
	controlAltSecondary:     argb("#06000000"),
	controlAltTertiary:      argb("#0F000000"),
	controlAltQuarternary:   argb("#18000000"),
	inputActive:             argb("#FFFFFFFF"),
	controlStrokeSecondary:  argb("#29000000"),
	onAccentStroke:          argb("#14FFFFFF"),
	onAccentStrokeSecondary: argb("#66000000"),
	textOnAccentSecondary:   argb("#80FFFFFF"),
	cardFill:                argb("#B3FFFFFF"),
	controlSolidFill:        argb("#FFFFFFFF"),
	textDisabled:            argb("#5C000000"),
	accentDisabled:          argb("#590088FF"),
	strongStrokeDisabled:    argb("#37000000"),
	textOnAccentDisabled:    argb("#FFFFFFFF"),
	controlFillDisabled:     argb("#4DF9F9F9"),
	accent:                  argb("#FF0088FF"),
	accentHover:             argb("#FF1E6EF4"),
	accentPressed:           argb("#FF0A7FFB"),
	accentDeepPressed:       argb("#FF1477F8"),
	accentSecondary:         argb("#FF34C759"),
	accentTertiary:          argb("#FFF0A400"),
	destructive:             argb("#FFFF383C"),
}

// fluentFont is Windows 11's typeface, Segoe UI Variable, at its optical
// size for text, then Segoe UI where it is missing, then the system's.
const fluentFont = "Segoe UI Variable Text, Segoe UI, system-ui"

// argb reads a color the way XAML writes one, #AARRGGBB: ui.Hex would take
// its first two digits for red.
func argb(s string) ui.Color {
	return ui.Hex("#" + s[3:] + s[1:3])
}
