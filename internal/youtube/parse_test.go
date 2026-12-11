package youtube

import "testing"

// A song row, a card and a radio's up-next carry YouTube Music's explicit
// badge into the track, and a song without one stays clean.
func TestExplicitBadge(t *testing.T) {
	const badge = `[{"musicInlineBadgeRenderer":{"icon":{"iconType":"MUSIC_EXPLICIT_BADGE"}}}]`
	const other = `[{"musicInlineBadgeRenderer":{"icon":{"iconType":"MUSIC_SOMETHING_ELSE"}}}]`
	row := func(id, badges string) string {
		return `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"` + id + `"},` +
			`"flexColumns":[{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Song ` + id + `"}]}}}],` +
			`"badges":` + badges + `}}`
	}
	root, err := parseNode([]byte(`{"contents":[` + row("a", badge) + `,` + row("b", other) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	for _, r := range root.collect("musicResponsiveListItemRenderer") {
		it, ok := listItem(r)
		if !ok || it.track == nil {
			t.Fatal("no song in the row")
		}
		got = append(got, it.track.Explicit)
	}
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("rows explicit %v, want [true false]", got)
	}

	card, _ := parseNode([]byte(`{"title":{"runs":[{"text":"Card"}]},"navigationEndpoint":{"watchEndpoint":{"videoId":"c"}},"subtitleBadges":` + badge + `}`))
	if it, ok := twoRowItem(card); !ok || it.track == nil || !it.track.Explicit {
		t.Errorf("card: %+v", it.track)
	}

	next, _ := parseNode([]byte(`{"x":[{"playlistPanelVideoRenderer":{"videoId":"d","title":{"runs":[{"text":"D"}]},"badges":` + badge + `}}]}`))
	if q := queueRows(next); len(q) != 1 || !q[0].Explicit {
		t.Errorf("up next: %+v", q)
	}
}
