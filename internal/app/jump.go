package app

import (
	"unicode"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Alphabetical jump-to-letter index (semantic zoom), showing the 8-column
// grid (&, #, A-Z, …) with available letters active and missing letters dimmed.

var jumpLetters = []string{
	"&", "#", "A", "B", "C", "D", "E", "F",
	"G", "H", "I", "J", "K", "L", "M", "N",
	"O", "P", "Q", "R", "S", "T", "U", "V",
	"W", "X", "Y", "Z", "…",
}

// letterJump is the open state of the jump-to-letter dialog.
type letterJump struct {
	open    bool
	targets map[string]int // bucket -> list row or scroll index
	jump    func(index int)
}

// letterBucket maps a display name to its bucket in jumpLetters: ASCII A–Z
// (folding common Latin diacritics), "#" for digits, "&" for punctuation or
// symbols, and "…" for other scripts (CJK, Cyrillic, etc.).
func letterBucket(s string) string {
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		if r >= 'a' && r <= 'z' {
			return string(r - 'a' + 'A')
		}
		if r >= 'A' && r <= 'Z' {
			return string(r)
		}
		if b := foldLatin(r); b != 0 {
			return string(b)
		}
		if unicode.IsDigit(r) {
			return "#"
		}
		if unicode.IsLetter(r) {
			return "…"
		}
		return "&"
	}
	return "&"
}

// foldLatin folds common Latin-1 accented letters to their ASCII uppercase base.
func foldLatin(r rune) rune {
	switch r {
	case 'À', 'Á', 'Â', 'Ã', 'Ä', 'Å', 'à', 'á', 'â', 'ã', 'ä', 'å':
		return 'A'
	case 'Ç', 'ç':
		return 'C'
	case 'È', 'É', 'Ê', 'Ë', 'è', 'é', 'ê', 'ë':
		return 'E'
	case 'Ì', 'Í', 'Î', 'Ï', 'ì', 'í', 'î', 'ï':
		return 'I'
	case 'Ñ', 'ñ':
		return 'N'
	case 'Ò', 'Ó', 'Ô', 'Õ', 'Ö', 'Ø', 'ò', 'ó', 'ô', 'õ', 'ö', 'ø':
		return 'O'
	case 'Ù', 'Ú', 'Û', 'Ü', 'ù', 'ú', 'û', 'ü':
		return 'U'
	case 'Ý', 'Ÿ', 'ý', 'ÿ':
		return 'Y'
	}
	return 0
}

// buildLetterTargets maps each bucket present among n items to the target
// index (list row or item index) of its first occurrence.
func buildLetterTargets(n int, name func(i int) string, targetOf func(i int) int) map[string]int {
	if n < 2 {
		return nil
	}
	targets := make(map[string]int, 16)
	for i := range n {
		b := letterBucket(name(i))
		if _, exists := targets[b]; !exists {
			targets[b] = targetOf(i)
		}
	}
	if len(targets) < 2 {
		return nil
	}
	return targets
}

// trackLetterTargets indexes tracks by whichever text column matches s
// (Artist, Album, or Title by default), mapping each bucket to its row index
// in a ui.List whose tracks start at rowOffset.
func trackLetterTargets(tracks []music.Track, s sortSpec, rowOffset int) map[string]int {
	return buildLetterTargets(len(tracks), func(i int) string {
		switch s.by {
		case sortArtist:
			return tracks[i].ArtistNames()
		case sortAlbum:
			return tracks[i].Album.Name
		default:
			return tracks[i].Name
		}
	}, func(i int) int { return i + rowOffset })
}

// scrollToListRow jumps a.trackList to row while keeping it clear of the top
// transport bar when possible.
func (a *app) scrollToListRow(row int) {
	a.trackList.ScrollTo(row, ui.Center)
}

// scrollToGridRow jumps a.pageScroll to the grid row containing item index i.
func (a *app) scrollToGridRow(c *ui.Context, i int, round bool) {
	across := lockupsAcross(a.effectiveWidth(c), round)
	row := i / max(across, 1)
	w := a.lockupWidth(c, across)
	minH := float32(60)
	if round {
		minH = 56
	}
	// Each grid row is the square cover (w), 6 gap, title/subtitle (minH), and 24 GapY.
	y := float32(row) * (w + 6 + minH + 24)
	a.pageScroll.ScrollTo(0, y, shelfPage)
}

// openLetterJump opens the jump-to-letter dialog for targets.
func (a *app) openLetterJump(targets map[string]int, jump func(index int)) {
	if len(targets) == 0 || jump == nil {
		return
	}
	a.closeFlyouts()
	a.jump = letterJump{open: true, targets: targets, jump: jump}
}

// jumpPill is a compact subtle button that opens the A–Z jump-to-letter grid,
// matching sortPill for page titles and the search bar.
func (a *app) jumpPill(c *ui.Context, targets map[string]int, jump func(index int)) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Height(30).PaddingX(10).Radius(radiusControl).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label(T("Go to letter"))
	b.Background(b.AnimateColor("bg", rowFill(b, p, false), fluentFast))
	fg := p.muted
	if b.Hovered() {
		fg = p.text
	}
	b.Children(func() {
		ui.Text(c, T("A–Z")).FontSize(typeBody).FontWeight(weightSemibold).TextColor(fg).SingleLine()
	})
	fluentTip(c, b, T("Go to letter"), p)
	if b.Clicked() {
		a.openLetterJump(targets, jump)
	}
	return b
}

// jumpDetailButton is a subtle pill button for detail headers matching
// sortDetailButton that opens the A–Z jump-to-letter grid.
func (a *app) jumpDetailButton(c *ui.Context, targets map[string]int, jump func(index int)) ui.Element {
	p := a.pal
	b := ui.ButtonBase(c).Height(pillHeight).PaddingX(14).Radius(pillHeight / 2).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label(T("Go to letter"))
	b.Background(b.AnimateColor("bg", a.subtleFill(b), fluentFast))
	b.Children(func() {
		ui.Text(c, T("A–Z")).FontSize(typeBody).FontWeight(weightSemibold).TextColor(p.text).SingleLine()
	})
	fluentTip(c, b, T("Go to letter"), p)
	if b.Clicked() {
		a.openLetterJump(targets, jump)
	}
	return b
}

// letterJumpDialog renders the centered 8-column alphabetical jump grid.
func (a *app) letterJumpDialog(c *ui.Context) {
	p := a.pal
	f := p.fluent
	j := &a.jump
	ui.DialogBase(c.Key("letter-jump"), &j.open, func(backdrop, panel ui.Element) {
		if len(j.targets) == 0 || j.jump == nil {
			j.open = false
			return
		}
		backdrop.Background(fluentSmoke).Transition(dialogMotion(nil))
		panel.Padding(24, 28).Radius(radiusOverlay).Background(f.layerAlt.Over(f.solidBase)).
			Border(1, f.surfaceStroke).Shadow(0, 32, 64, 0, f.shadow).Label(T("Go to letter")).
			Transition(dialogMotion(&ui.Motion{Scale: 0.96, Opacity: 0}))
		ui.Grid(c).Columns(8).GapX(8).GapY(8).Children(func() {
			for _, letter := range jumpLetters {
				idx, ok := j.targets[letter]
				if !ok {
					ui.Box(c.Key(letter)).Size(44, 44).Center().Children(func() {
						ui.Text(c, letter).FontSize(20).TextColor(f.textDisabled).SingleLine()
					})
					continue
				}
				cell := ui.ButtonBase(c.Key(letter)).Size(44, 44).Center().Radius(radiusControl).FocusRing(true).Label(letter)
				cell.Background(cell.AnimateColor("bg", rowFill(cell, p, false), fluentFast))
				cell.Children(func() {
					ui.Text(c, letter).FontSize(20).TextColor(p.text).SingleLine()
				})
				if cell.Clicked() {
					fn := j.jump
					j.open = false
					fn(idx)
				}
			}
		})
	})
}
