package youtube

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"bitchord/internal/music"
)

// fakeYouTube answers the source's calls with ok, keeping the body of each
// browse/edit_playlist call.
type fakeYouTube struct{ edits []map[string]any }

func (f *fakeYouTube) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	if strings.Contains(r.URL.Path, "browse/edit_playlist") {
		var m map[string]any
		json.Unmarshal(body, &m)
		f.edits = append(f.edits, m)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader([]byte(`{"status":"STATUS_SUCCEEDED"}`))), Header: http.Header{}}, nil
}

// signedInSource is a source signed in, whose calls go to f, knowing the
// rows of playlist PL1 as rows.
func signedInSource(f *fakeYouTube, rows []entry) *Source {
	c := NewClient()
	c.HTTP = &http.Client{Transport: f}
	c.cookie, c.scoped, c.visitor = "SAPISID=x", true, "v"
	s := &Source{client: c, tracks: map[string]music.Track{}}
	s.rememberEntries("PL1", rows)
	return s
}

// actions are the actions of the last edit f was sent, as JSON gives them.
func (f *fakeYouTube) actions(t *testing.T) []map[string]any {
	t.Helper()
	if len(f.edits) == 0 {
		t.Fatal("no edit was sent")
	}
	var out []map[string]any
	for _, a := range f.edits[len(f.edits)-1]["actions"].([]any) {
		out = append(out, a.(map[string]any))
	}
	return out
}

var fourRows = []entry{{"a", "sa"}, {"b", "sb"}, {"c", "sc"}, {"d", "sd"}}

// Moving a song sends its row before the row that will follow it, none at
// the end, and remembers the new order for the next move.
func TestMovePlaylistTrack(t *testing.T) {
	f := &fakeYouTube{}
	s := signedInSource(f, fourRows)
	if err := s.MovePlaylistTrack("VLPL1", 0, 2); err != nil {
		t.Fatal(err)
	}
	a := f.actions(t)[0]
	if a["setVideoId"] != "sa" || a["movedSetVideoIdSuccessor"] != "sd" {
		t.Errorf("moving a to the third place sent %v", a)
	}
	if got := f.edits[0]["playlistId"]; got != "PL1" {
		t.Errorf("edited playlist %v, want PL1 without its VL", got)
	}
	// b c a d: d to the end.
	if err := s.MovePlaylistTrack("PL1", 3, 3); err != nil || len(f.edits) != 1 {
		t.Fatalf("a move in place was sent: %v", err)
	}
	if err := s.MovePlaylistTrack("PL1", 0, 3); err != nil {
		t.Fatal(err)
	}
	a = f.actions(t)[0]
	if _, ok := a["movedSetVideoIdSuccessor"]; a["setVideoId"] != "sb" || ok {
		t.Errorf("moving b to the end sent %v", a)
	}
	rows, _ := s.rowsOf("PL1")
	var order []string
	for _, r := range rows {
		order = append(order, r.video)
	}
	if !slices.Equal(order, []string{"c", "a", "d", "b"}) {
		t.Errorf("remembered %v", order)
	}
}

// Taking a song out sends its row's own ID with the song's, for each row
// it is in, and forgets those rows.
func TestRemoveFromPlaylist(t *testing.T) {
	f := &fakeYouTube{}
	s := signedInSource(f, append(slices.Clone(fourRows), entry{"b", "sb2"}))
	if err := s.RemoveFromPlaylist("PL1", []string{"b"}); err != nil {
		t.Fatal(err)
	}
	acts := f.actions(t)
	if len(acts) != 2 || acts[0]["setVideoId"] != "sb" || acts[1]["setVideoId"] != "sb2" || acts[0]["removedVideoId"] != "b" {
		t.Errorf("sent %v", acts)
	}
	rows, _ := s.rowsOf("PL1")
	if len(rows) != 3 || slices.ContainsFunc(rows, func(r entry) bool { return r.video == "b" }) {
		t.Errorf("remembered %v", rows)
	}
}

// A playlist's page gives each row's own ID, in order, and the library's
// card of a playlist the listener made credits them by name.
func TestPlaylistRowsAndOwner(t *testing.T) {
	root, err := parseNode([]byte(`{"contents":[
		{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"a","playlistSetVideoId":"sa"}}},
		{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"b"}}},
		{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"c","playlistSetVideoId":"sc"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := entries(root); !slices.Equal(got, []entry{{"a", "sa"}, {"c", "sc"}}) {
		t.Errorf("rows %v", got)
	}
	mine := music.Playlist{Description: "Playlist • 小明 • 12 songs"}
	if !ownedBy(mine, "小明") || ownedBy(mine, "") || ownedBy(music.Playlist{Description: "Playlist • YouTube Music"}, "小明") {
		t.Error("told the listener's playlists wrong")
	}
}
