package app

import (
	"image"
	"image/draw"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// Clicking the account, here in the rail, drops its flyout, which takes
// the focus so the arrows walk its links, and Escape or a second click puts
// it away.
func TestAccountMenu(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	addFake(a, newFakeSource("other"))
	a.account = &music.Account{ID: "1", Name: "小明"}
	tt := ui.NewTester(a.view, 1000, 700)
	tt.Frame()

	if err := tt.Click("小明"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.accountOpen {
		t.Fatal("flyout not open")
	}
	if !tt.Focused("Sign Out") {
		t.Fatal("the first link has no focus")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.Focused("Switch to other") {
		t.Fatal("Down did not move to the other source")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.accountOpen {
		t.Fatal("Escape left the flyout open")
	}

	tt.Click("小明")
	tt.Frame()
	tt.Click("小明")
	tt.Frame()
	if a.accountOpen {
		t.Fatal("a second click left the flyout open")
	}
}

// The account flyout's last links switch to another source, and put the
// flyout away.
func TestAccountSwitchesSource(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	addFake(a, newFakeSource("other"))
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Sign In"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	clickMenuItem(t, tt, "Switch to other")
	if a.library.id != "other" || a.accountOpen {
		t.Errorf("source %q, flyout open %v", a.library.id, a.accountOpen)
	}
}

// View Profile in the account flyout opens the listener's own page at the
// source, and loads it anew each time, as what they follow changes on other
// pages.
func TestAccountMyPage(t *testing.T) {
	shellOffMac(t)
	a := newTestApp()
	ch := posts(a)
	a.account = &music.Account{ID: "1", Name: "小明", Page: "user:1"}
	asked := make(chan string, 4)
	fake(a).browse = func(page string) (*music.Browse, error) {
		asked <- page
		return &music.Browse{Title: "小明", ImageURL: "https://example.com/a.jpg", Description: "3 关注 · 5 粉丝\n你好",
			Sections: []music.Section{{Title: "创建的歌单", Empty: "暂无公开歌单"}}}, nil
	}
	tt := ui.NewTester(a.view, 1000, 700)
	tt.Frame()

	tt.Click("小明")
	tt.Frame()
	if !tt.Focused("View Profile") {
		t.Fatal("View Profile isn't first in the flyout")
	}
	if err := tt.Click("View Profile"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := (route{page: pageBrowse, id: "user:1", src: "fake"}); a.route != want || a.accountOpen {
		t.Fatalf("route %+v, flyout open %v", a.route, a.accountOpen)
	}
	if got := wait(t, asked, "the page"); got != "user:1" {
		t.Fatalf("asked for %q", got)
	}
	runPost(t, ch)
	tt.Frame()

	a.open(route{page: pageHome})
	tt.Frame()
	tt.Click("小明")
	tt.Frame()
	tt.Click("View Profile")
	wait(t, asked, "the page again")
}

// With MM_FRAMES set, saves the foot of the pane with the account flyout
// open, light and dark.
func TestAccountMenuFrames(t *testing.T) {
	dir := os.Getenv("MM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, dark := range []bool{false, true} {
		a := newTestApp()
		a.account = &music.Account{ID: "1", Name: "小明"}
		tt := ui.NewTester(a.view, 1400, 600)
		tt.SetDark(dark)
		tt.Frame()
		tt.Click("小明")
		tt.Advance(time.Second)
		tt.Frame()
		img := tt.Image()
		s := float32(img.Bounds().Dx()) / 1400
		crop := image.Rect(0, int(200*s), int((paneWidth+40)*s), img.Bounds().Dy())
		out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
		draw.Draw(out, out.Bounds(), img, crop.Min, draw.Src)
		name := "account-light.png"
		if dark {
			name = "account-dark.png"
		}
		saveFrame(t, dir, name, out)
	}
}
