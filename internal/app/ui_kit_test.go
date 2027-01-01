package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/i18n"
)

// Durations read as minutes and seconds, and counts shortly, as people read
// them in the listener's language.
func TestClockAndCount(t *testing.T) {
	defer i18n.SetLanguage(i18n.English)
	if s := clock(185 * time.Second); s != "3:05" {
		t.Error(s)
	}
	for _, c := range []struct {
		language string
		n        int
		want     string
	}{
		{i18n.English, 9999, "9999"},
		{i18n.English, 56789, "56.8K"},
		{i18n.English, 1234567, "1.2M"},
		{i18n.Chinese, 56789, "5.7万"},
		{i18n.Chinese, 123456789, "1.2亿"},
	} {
		i18n.SetLanguage(c.language)
		if s := count(c.n); s != c.want {
			t.Errorf("%s: count(%d) = %q, want %q", c.language, c.n, s, c.want)
		}
	}
	for _, c := range []struct {
		language string
		n        int64
		short    string
		plays    string
	}{
		{i18n.English, 1, "1", "1 play"},
		{i18n.English, 850, "850", "850 plays"},
		{i18n.English, 4_000, "4K", "4K plays"},
		{i18n.English, 1_500, "1.5K", "1.5K plays"},
		{i18n.English, 56_000_000, "56M", "56M plays"},
		{i18n.English, 1_200_000_000, "1.2B", "1.2B plays"},
		{i18n.Chinese, 1, "1", "1 次播放"},
		{i18n.Chinese, 56_000_000, "5600万", "5600万 次播放"},
		{i18n.Chinese, 1_200_000_000, "12亿", "12亿 次播放"},
	} {
		i18n.SetLanguage(c.language)
		if got := i18n.ShortCount(c.n); got != c.short {
			t.Errorf("%s: ShortCount(%d) = %q, want %q", c.language, c.n, got, c.short)
		}
		if got := i18n.Plays(c.n); got != c.plays {
			t.Errorf("%s: Plays(%d) = %q, want %q", c.language, c.n, got, c.plays)
		}
	}
}

// A click on a pivot's header shows its tab, and only that click reports a
// change.
func TestPivotHeadersClick(t *testing.T) {
	tab, changes := 0, 0
	tt := ui.NewTester(func(c *ui.Context) {
		p := paletteFor(c.Theme())
		if pivotHeaders(c, &tab, p, "Details", "Artwork", "Lyrics") {
			changes++
		}
	}, 400, 100)
	settled(tt)
	if err := tt.Click("Artwork"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	if tab != 1 || changes != 1 {
		t.Errorf("after clicking Artwork: tab %d, %d changes; want tab 1, 1 change", tab, changes)
	}
}

// A combo box opens its options over itself, the chosen one on the box, as
// WinUI's ComboBox does, rather than dropping them below it.
func TestComboBoxOpensOverChoice(t *testing.T) {
	choice := "High"
	tt := ui.NewTester(func(c *ui.Context) {
		th := *c.Theme()
		p := paletteFor(&th)
		ui.Column(c).Padding(200, 40).Children(func() {
			comboBox(c, &choice, []string{"Low", "Medium", "High"}, p).Label("Quality")
		})
	}, 400, 400)
	settled(tt)
	box, ok := tt.Find("Quality")
	if !ok {
		t.Fatal("no combo box")
	}
	if err := tt.Click("Quality"); err != nil {
		t.Fatal(err)
	}
	settled(tt)
	low, ok := tt.Find("Low")
	if !ok {
		t.Fatal("the popup did not open")
	}
	// Low is two options, 36 apart, above High, which is on the box.
	want := box.Y + box.H/2 - 2*36
	if got := low.Y + low.H/2; got < want-1 || got > want+1 {
		t.Errorf("Low's center at %v, want %v (High on the box at %v)", got, want, box.Y+box.H/2)
	}
}
