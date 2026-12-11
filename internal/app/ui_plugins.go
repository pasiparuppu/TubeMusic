package app

import (
	"hash/fnv"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// The plugins on the settings' General page: a card each, as the
// design's ExpanderSettingContainerStyle, with what it asks of the
// listener, its settings and who's signed in to it.

// pluginTileSize is the size of the square at the start of a plugin's card,
// where SettingContainerView has its icon.
const pluginTileSize = 32

// pluginCard is a plugin: what it is, where it came from and who's signed in, and
// its controls, in its head; and under it, while it's on, what it can reach and
// what it asks of the listener.
func (a *app) pluginCard(c *ui.Context, lib *library, p palette) {
	info := lib.src.Info()
	enabled := a.pluginEnabled(lib)
	g, guards := lib.src.(guarded)
	asks := guards && (len(g.Permissions().Network) > 0 || len(g.Permissions().Process) > 0)
	var body func()
	if enabled && (asks || len(info.Settings) > 0) {
		body = func() {
			if asks {
				a.pluginPermissions(c.Key("permissions"), lib, g, p)
			}
			if len(info.Settings) > 0 {
				ui.Grid(c.Key("settings")).Columns(a.settingColumns(c)).GapX(24).GapY(14).Children(func() {
					for _, st := range info.Settings {
						a.sourceSetting(c.Key(st.Key), lib, st, p)
					}
				})
			}
		}
	}
	a.pluginFrame(c, p, lib, enabled, func() {
		a.pluginTile(c, lib)
	}, func() {
		// SettingsPageItemHeaderStyle, then SettingsPageItemDescriptionStyle
		// 4 under it: its version, where it came from, with a link to its
		// repository, and who's signed in.
		settingsHeader.on(ui.Text(c, lib.name())).SingleLine().Shrink(1).MinWidth(0)
		from, url := pluginFrom(lib)
		var said []string
		if info.Version != "" {
			said = append(said, info.Version)
		}
		if url == "" && from != "" {
			said = append(said, from)
		}
		if enabled && !lib.needsSetup && lib.account != nil {
			said = append(said, Tf("Signed in as %s", lib.account.Name))
		}
		if url != "" || len(said) > 0 {
			ui.Row(c).MinWidth(0).Margin(4, 24, 0, 0).Children(func() {
				if url != "" {
					fluentTip(c, settingsDescription.on(ui.Link(c, from, url)).TextColor(p.accentText).SingleLine().Shrink(0), T("Open on GitHub"), p)
					if len(said) > 0 {
						said[0] = " · " + said[0]
					}
				}
				if len(said) > 0 {
					settingsDescription.on(ui.Text(c, strings.Join(said, " · "))).Opacity(0.6).SingleLine().Shrink(1).MinWidth(0)
				}
			})
		}
		if enabled && lib.needsSetup {
			notice(c, p, setupNotice(lib, info))
		}
		a.pluginUpdateError(c, lib, p)
	}, func() {
		a.pluginUpdateButton(c, lib, p)
		switch {
		case !enabled:
		case lib.account == nil && lib.accountUnknown():
			// A source not yet used hasn't said who's signed in: asked now, its
			// card offers no sign-in to someone who already is.
			a.loadAccount(lib)
		case lib.account != nil && lib.can("signOut"):
			if textButton(c.Key("sign-out"), T("Sign Out"), p, false).Clicked() {
				a.signOut(lib)
			}
		case lib.account == nil && lib.can("signIn"):
			if accentButton(c.Key("sign-in"), nil, T("Sign In"), p, false).Clicked() {
				a.promptSignIn(lib)
			}
		}
		a.pluginMenu(c, lib, p)
		a.pluginSwitch(c, lib, p)
	}, body)
}

// pluginFrame is a plugin's card, as ExpanderSettingContainerStyle: its
// header, at least 64 tall, padded 16 at its start and 8 at its end, holds
// its tile, 15 before what's said of it, and its controls 10 in from the
// end, then, if it has a body, a chevron in a box of 32 that opens and
// shuts it, as a click on the header does but on its controls; the body, on the page's background under a line of
// CardStroke, padded 16. One that's off fades, but for its controls. One
// just installed is ringed in the accent, and scrolled to as it first
// shows.
func (a *app) pluginFrame(c *ui.Context, p palette, lib *library, enabled bool, tile, about, controls, body func()) {
	fade := float32(1)
	if !enabled {
		fade = 0.5
	}
	in := &a.installer
	st := a.settingsUI()
	open := !st.shut[lib.id]
	card := settingsCard(c, p).Margin(4, 0, 0, 0)
	marked := card.AnimateTo("marked", boolTo(in.marked == lib.id), ui.Animation{Duration: 240 * time.Millisecond})
	card.Border(1, p.fluent.cardStroke.Mix(p.accent, marked)).
		Shadow(0, 0, 0, 3*marked, p.accent.Alpha(0.18*marked))
	if in.marked == lib.id && in.reveal {
		in.reveal = false
		card.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter, Animation: &ui.Smooth})
	}
	card.Children(func() {
		h := ui.Row(c.Key("header")).MinHeight(64).PaddingStart(16).PaddingEnd(8).AlignItems(ui.Center)
		if body != nil {
			// The header is the expander's toggle, as its ToggleButton is,
			// under the pointer: a click on it but on its controls opens
			// and shuts the body. The chevron's button is the toggle for
			// the keys and assistive technology.
			h.Radius(radiusControl).Background(h.AnimateColor("bg", rowFill(h, p, false), fluentFast))
		}
		h.Children(func() {
			ui.Box(c).Shrink(0).MarginEnd(15).Opacity(fade).Children(tile)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).PaddingY(12).Opacity(fade).Children(about)
			ui.Row(c).Gap(8).MarginEnd(10).AlignItems(ui.Center).Shrink(0).Children(controls)
			if body == nil {
				return
			}
			b := ui.ButtonBase(c.Key("expand")).Size(32, 32).Shrink(0).Center().Radius(radiusControl).
				Label(Tf("Settings for %s", lib.name())).FocusRing(true)
			b.Background(b.AnimateColor("bg", rowFill(b, p, false), fluentFast))
			turn := b.AnimateTo("turn", boolTo(open), ui.Animation{Duration: 167 * time.Millisecond})
			b.Children(func() {
				ui.Icon(c, atWeight(iconDown, symbolRegular)).Size(12, 12).TextColor(p.text).Rotate(180 * turn)
			})
			if b.Clicked() {
				open = !open
				st.shut[lib.id] = !open
			}
		})
		if body != nil && h.Clicked() {
			open = !open
			st.shut[lib.id] = !open
		}
		if body == nil || !open {
			return
		}
		ui.Column(c).Padding(16).Gap(14).Background(settingsPageColor(p)).
			BorderWidth(1, 0, 0, 0).BorderColor(p.fluent.cardStroke).Children(body)
	})
}

// pluginPermissions says what a plugin can reach, and asks before it may start
// programs, which can do anything the listener can. It may not until they say.
func (a *app) pluginPermissions(c *ui.Context, lib *library, g guarded, p palette) {
	perms := g.Permissions()
	ui.Column(c).Gap(10).Children(func() {
		if len(perms.Network) > 0 {
			reach := Tf("Can reach %s", strings.Join(perms.Network, ", "))
			if slices.Contains(perms.Network, "*") {
				reach = T("Can reach any website")
			}
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconGlobe).Size(14, 14).TextColor(p.muted).Shrink(0)
				ui.Text(c, reach).FontSize(typeCaption).TextColor(p.muted).LineHeight(1.4).Shrink(1).MinWidth(0)
			})
		}
		if len(perms.Process) == 0 {
			return
		}
		// Allowed, it's a line as the network's is; not yet, it asks, in the
		// accent's tint, for it may be what the plugin needs to work.
		granted := g.Granted()
		box := ui.Row(c).Gap(10).AlignItems(ui.Center)
		color := p.muted
		if !granted {
			box.Padding(10, 12).Radius(radiusControl).Background(p.accent.Alpha(0.08)).Border(1, p.accent.Alpha(0.18)).Margin(2, 0, 0, 0)
			color = p.text
		}
		box.Children(func() {
			ui.Icon(c, iconTerminal).Size(14, 14).TextColor(color).Shrink(0)
			text := programsWarning(perms.Process)
			if granted {
				text = T("Allowed to start programs")
			}
			ui.Text(c, text).FontSize(typeCaption).TextColor(color).LineHeight(1.4).Grow(1).Shrink(1).MinWidth(0)
			label := T("Allow Programs")
			if granted {
				label = T("Stop Allowing")
			}
			if textButton(c.Key("grant"), label, p, false).Clicked() {
				a.grantPrograms(lib, g, !granted)
			}
		})
	})
}

// boolTo is 1 for true and 0 for false, as an animation's target.
func boolTo(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

// settingColumns is how many of a plugin's settings fit side by side in its
// card, on the settings' page.
func (a *app) settingColumns(c *ui.Context) int {
	w, _ := c.Size()
	page := min(w-settingsNavStart-settingsNavEnd, settingsMaxWidth) - 2*settingsStackInset
	inner := page - 2*16
	if inner >= 2*320+24 {
		return 2
	}
	return 1
}

// ownerAvatar is the picture of an account on GitHub, at the size of a plugin's
// tile; tests replace it, to reach no network.
var ownerAvatar = func(owner string) string {
	return "https://github.com/" + url.PathEscape(owner) + ".png?size=120"
}

// pluginIcon is the picture on a plugin's tile: the icon it names, or else, for
// one installed from GitHub, its owner's picture; or "" for none.
func pluginIcon(lib *library) string {
	plug := pluginOf(lib)
	if plug == nil {
		return ""
	}
	if icon := plug.Icon(); icon != "" {
		return icon
	}
	if o := plug.Origin(); o != nil {
		owner, _, _ := strings.Cut(o.Repo, "/")
		return ownerAvatar(owner)
	}
	return ""
}

// pluginTile is the square at the start of a plugin's card: its icon, fading in
// over its monogram, which stays where there's none, or it doesn't load.
func (a *app) pluginTile(c *ui.Context, lib *library) {
	var bmp *ui.Bitmap
	if icon := pluginIcon(lib); icon != "" {
		bmp = bitmap(a.art.get(sized(icon, pluginTileSize*3), false))
	}
	box := ui.Box(c).Size(pluginTileSize, pluginTileSize).Radius(radiusControl).Shrink(0)
	in := artIn(box, bmp)
	box.Children(func() {
		if in < 1 {
			monogram(c, lib.name(), lib.id)
		}
		artImage(c, bmp, 10, in)
	})
}

// monogram is a plugin's tile: the first letter of its name, on a color of its
// own, which its ID chooses, to stay the same as it's renamed.
func monogram(c *ui.Context, name, id string) {
	letter := "?"
	for _, r := range strings.TrimSpace(name) {
		letter = strings.ToUpper(string(r))
		break
	}
	h := fnv.New32a()
	h.Write([]byte(id))
	hue := float32(h.Sum32() % 360)
	top, bottom := ui.Oklch(0.7, 0.14, hue), ui.Oklch(0.56, 0.16, hue+20)
	ui.Box(c).Size(pluginTileSize, pluginTileSize).Radius(radiusControl).Shrink(0).Center().
		Gradient(top, bottom, 180).
		Children(func() {
			ui.Text(c, letter).FontSize(typeBodyLarge).FontWeight(weightSemibold).TextColor(ui.RGB(255, 255, 255))
		})
}

// notice says what a plugin wants before it works, in the accent's color, by a
// dot of it.
func notice(c *ui.Context, p palette, text string) {
	ui.Row(c).Gap(6).AlignItems(ui.Start).Margin(2, 0, 0, 0).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(p.accent).Margin(5, 0, 0, 0).Shrink(0)
		ui.Text(c, text).FontSize(typeCaption).TextColor(p.accentText).LineHeight(1.4).Shrink(1).MinWidth(0)
	})
}
