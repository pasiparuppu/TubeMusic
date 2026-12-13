package app

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"bitchord/internal/music"
)

// A source that wants signing in, unasked, opens a dialog that lets the
// listener pick another platform; signed in there, it's the one that shows.
func TestSignInAsksForPlatform(t *testing.T) {
	a := newTestApp()
	other := newFakeSource("other")
	other.info.Name = "Other Music"
	other.signIn = func() (*music.Account, error) { return &music.Account{ID: "1", Name: "Sam"}, nil }
	otherLib := addFake(a, other)
	ch := posts(a)
	fake(a).playlist = func(string) (*music.Playlist, error) { return nil, music.ErrSignIn }
	a.open(route{page: pagePlaylist, id: "7"})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	runPost(t, ch)
	settled(tt)
	if !a.signIn.open || !a.signIn.choose || a.signIn.lib != a.library {
		t.Fatalf("dialog %+v", a.signIn)
	}
	if !tt.HasText("Choose Your Platform") || tt.HasText("You'll finish signing in with the plugin, on a page it opens.") {
		t.Fatalf("the dialog says %q", tt.Texts())
	}
	if dir := os.Getenv("MM_FRAMES"); dir != "" {
		saveFrame(t, dir, "signin-platform.png", tt.Image())
	}
	a.pickSignIn(otherLib)
	a.startSignIn()
	until(t, ch, func() bool { return otherLib.account != nil })
	settled(tt)
	if a.signIn.open {
		t.Error("the dialog stayed")
	}
	if a.library != otherLib {
		t.Errorf("showing %s, not the platform signed in to", a.library.id)
	}
}

// A platform that wants its server first takes the listener to its card
// in the settings.
func TestSignInPlatformNeedingSetup(t *testing.T) {
	a := newTestApp()
	server := newFakeSource("server")
	server.signIn = func() (*music.Account, error) { return nil, music.ErrSetup }
	lib := addFake(a, server)
	ch := posts(a)
	a.promptPlatformSignIn(a.library)
	a.pickSignIn(lib)
	a.startSignIn()
	until(t, ch, func() bool { return !a.signIn.waiting })
	if a.signIn.open {
		t.Error("the dialog stayed")
	}
	if !lib.needsSetup || a.settingsPage != settingsGeneral || a.route.page != pageSettings {
		t.Errorf("needs setup %v, settings page %q, page %v", lib.needsSetup, a.settingsPage, a.route.page)
	}
}

// With one platform to sign in to, there's nothing to choose.
func TestSignInOnePlatform(t *testing.T) {
	a := newTestApp()
	a.promptPlatformSignIn(a.library)
	if !a.signIn.open || a.signIn.choose {
		t.Errorf("dialog %+v", a.signIn)
	}
}
