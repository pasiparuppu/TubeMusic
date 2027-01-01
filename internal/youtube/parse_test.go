package youtube

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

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

// Play counts from YouTube Music's list rows (both in their own column and
// inside a subtitle) and cards parse into Track.Plays, while a song title that
// looks like a play count is not mistaken for one.
func TestPlayCounts(t *testing.T) {
	flexCol := func(text string) string {
		return `{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"` + text + `"}]}}}`
	}
	row := func(id string, cols ...string) string {
		s := `{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"` + id + `"},"flexColumns":[`
		for i, c := range cols {
			if i > 0 {
				s += ","
			}
			s += flexCol(c)
		}
		return s + `]}}`
	}
	raw := `{"contents":[` +
		row("a", "Instant Crush", "Daft Punk • Random Access Memories • 5:38", "1.2B plays") + `,` +
		row("b", "Give Life Back to Music", "Daft Punk", "56M plays") + `,` +
		row("c", "Voyager", "Daft Punk • 349K plays", "Discovery") + `,` +
		row("d", "Demo", "Indie • 1,234 plays") + `,` +
		row("e", "First", "New • 1 play") + `,` +
		row("f", "Live Clip", "Band • 2.5M views") + `,` +
		row("g", "100 plays", "Band • Album • 3:00") + `,` +
		row("h", "No Count", "Artist", "Album") +
		`]}`
	root, err := parseNode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{1_200_000_000, 56_000_000, 349_000, 1_234, 1, 2_500_000, 0, 0}
	rows := root.collect("musicResponsiveListItemRenderer")
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for i, r := range rows {
		it, ok := listItem(r)
		if !ok || it.track == nil {
			t.Fatalf("row %d: no track", i)
		}
		if it.track.Plays != want[i] {
			t.Errorf("row %d (%q): Plays = %d, want %d", i, it.track.Name, it.track.Plays, want[i])
		}
	}

	card, err := parseNode([]byte(`{"title":{"runs":[{"text":"Clip"}]},"subtitle":{"runs":[{"text":"Band • 42K views"}]},"navigationEndpoint":{"watchEndpoint":{"videoId":"v1"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if it, ok := twoRowItem(card); !ok || it.track == nil || it.track.Plays != 42_000 {
		t.Errorf("card: %+v", it.track)
	}
}

// suggestions reads both search history and query completions across either
// wrapper YouTube Music returns, in order and without duplicates.
func TestSuggestions(t *testing.T) {
	body := `{"contents":[
		{"searchSuggestionsSectionRenderer":{"contents":[
			{"historySuggestionRenderer":{"suggestion":{"runs":[{"text":"daft"},{"text":" punk"}]},"navigationEndpoint":{"searchEndpoint":{"query":"daft punk"}}}},
			{"searchSuggestionRenderer":{"suggestion":{"runs":[{"text":"daft punk"}]},"navigationEndpoint":{"searchEndpoint":{"query":"daft punk"}}}},
			{"searchSuggestionRenderer":{"suggestion":{"runs":[{"text":"daft punk"},{"text":" live"}]}}}
		]}},
		{"sectionListRenderer":{"contents":[
			{"musicShelfRenderer":{"contents":[
				{"searchSuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"daft punk get lucky"}}}}
			]}}
		]}}
	]}`
	root, err := parseNode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"daft punk", "daft punk live", "daft punk get lucky"}
	if got := suggestions(root); !slices.Equal(got, want) {
		t.Errorf("suggestions = %q, want %q", got, want)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Suggest falls back to an anonymous request when a signed-in request fails.
func TestSuggestFallsBackToAnonymous(t *testing.T) {
	c := NewClient()
	c.visitor = "Cgtestvisitor"
	c.SetCookie("SAPISID=fake/token")
	c.scoped = true
	c.loggedIn = true
	c.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" {
			return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("unauthorized"))}, nil
		}
		body := `{"contents":[{"searchSuggestionsSectionRenderer":{"contents":[
			{"searchSuggestionRenderer":{"navigationEndpoint":{"searchEndpoint":{"query":"daft punk"}}}}
		]}}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	s := &Source{client: c}
	got, err := s.Suggest("daft")
	if err != nil || !slices.Equal(got, []string{"daft punk"}) {
		t.Fatalf("Suggest = %q, %v", got, err)
	}
}
