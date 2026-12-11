package app

import "github.com/egoist/mygo/ui"

// textStyle is one of the design's text styles: a size
// and a line height in DIPs, and a weight. Its Emph styles are bold in
// XAML, drawn in the SemiBold face, which is what they take here.
type textStyle struct {
	size, line float32
	weight     int
}

// weightSemilight is the weight of the design's largest titles.
const weightSemilight = 350

// The design's type ramp, smallest first. Caption1 and Caption2 are
// Footnote's, Subheadline is Callout's, and the WinUI names it maps
// (CaptionTextBlockStyle, BodyTextBlockStyle, TitleTextBlockStyle, …) are
// noted by the style they are.
var (
	textFootnote     = textStyle{10, 13, weightRegular}
	textFootnoteEmph = textStyle{10, 13, weightSemibold}
	// textCaption1 is CaptionTextBlockStyle.
	textCaption1     = textFootnote
	textCaption1Emph = textFootnoteEmph
	textSubhead      = textStyle{11, 14, weightRegular}
	textSubheadEmph  = textStyle{11, 12, weightSemibold}
	textCallout      = textStyle{12, 15, weightRegular}
	textCalloutMed   = textStyle{12, 15, 500}
	textCalloutEmph  = textStyle{12, 15, weightSemibold}
	// textBody is BodyTextBlockStyle; textHeadline, BaseTextBlockStyle.
	textBody         = textStyle{14, 16, weightRegular}
	textBodyEmph     = textStyle{14, 16, weightSemibold}
	textBodyTall     = textStyle{14, 18, weightRegular}
	textBodyEmphTall = textStyle{14, 18, weightSemibold}
	textHeadline     = textStyle{14, 16, weightRegular}
	textHeadlineEmph = textStyle{14, 16, weightSemibold}
	textTitle4       = textStyle{14, 18, weightRegular}
	textTitle3       = textStyle{16, 20, weightRegular}
	textTitle3Emph   = textStyle{16, 20, weightSemibold}
	// textTitle2 is SubtitleTextBlockStyle; textTitle1, TitleTextBlockStyle.
	textTitle2      = textStyle{17, 22, weightRegular}
	textTitle2Emph  = textStyle{17, 22, weightSemibold}
	textTitle1      = textStyle{24, 28, weightRegular}
	textTitle1Emph  = textStyle{24, 28, weightSemibold}
	textLargeTitle  = textStyle{26, 32, weightRegular}
	textLargeEmph   = textStyle{26, 32, weightSemibold}
	textXLargeTitle = textStyle{34, 40, weightSemilight}
	// textXLargeEmph is HeaderTextBlockStyle's bold step, as the settings'
	// breadcrumb takes it.
	textXLargeEmph   = textStyle{34, 40, weightSemibold}
	textXXLargeTitle = textStyle{42, 50, weightSemilight}
	textXXLargeEmph  = textStyle{42, 50, weightSemibold}
)

// on sets e's text in the style: its size, weight and line height.
func (s textStyle) on(e ui.Element) ui.Element {
	return e.FontSize(s.size).FontWeight(s.weight).LineHeight(s.line / s.size)
}

// styledText is text in the style s.
func styledText(c *ui.Context, text string, s textStyle) ui.Element {
	return s.on(ui.Text(c, text))
}
