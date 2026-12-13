package player

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"bitchord/internal/music"
)

// streamer answers the same stream for any track, counting how often it's asked.
type streamer struct {
	nothing
	st    music.Stream
	asked *int
}

func (s streamer) Info() music.Info { return music.Info{ID: "src", Playback: music.PlaybackStream} }
func (s streamer) Stream(id, quality string) (*music.Stream, error) {
	*s.asked++
	st := s.st
	return &st, nil
}

// A song saved comes from its source with the headers the source says it
// needs, and a song kept in the cache is saved from there, without asking.
func TestSaveSong(t *testing.T) {
	audio := []byte("ID3 not really a song")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		w.Write(audio)
	}))
	defer srv.Close()
	var asked int
	src := streamer{st: music.Stream{URL: srv.URL, Type: "flac", Headers: map[string]string{"Authorization": "Bearer token"}}, asked: &asked}
	p := New(func(func()) {})
	p.Cache = NewCache(t.TempDir(), 1<<30)
	dir := t.TempDir()

	song, err := p.FindSong(src, music.Track{ID: "1", Source: "src"}, "high")
	if err != nil {
		t.Fatal(err)
	}
	if song.Type != "flac" {
		t.Errorf("type %q", song.Type)
	}
	path := filepath.Join(dir, "a.flac")
	if err := song.SaveTo(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, audio) {
		t.Errorf("saved %q", b)
	}

	kept := []byte("kept in the cache")
	st := &music.Stream{Quality: "lossless", Type: "ogg"}
	f := p.Cache.part(st)
	f.Write(kept)
	f.Close()
	p.Cache.keep("src", "2", "lossless", st, f.Name(), int64(len(kept)))
	asked = 0
	song, err = p.FindSong(src, music.Track{ID: "2", Source: "src"}, "high")
	if err != nil {
		t.Fatal(err)
	}
	if asked != 0 || song.Type != "ogg" {
		t.Errorf("asked the source %d times, for a song of type %q", asked, song.Type)
	}
	path = filepath.Join(dir, "b.ogg")
	if err := song.SaveTo(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, kept) {
		t.Errorf("saved %q", b)
	}
}

// A song cut short on its way leaves the file it was to replace as it was, and
// nothing beside it.
func TestSaveSongCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(1000))
		w.Write([]byte("half"))
	}))
	defer srv.Close()
	var asked int
	src := streamer{st: music.Stream{URL: srv.URL, Type: "mp3"}, asked: &asked}
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	os.WriteFile(path, []byte("before"), 0o644)

	song, err := New(func(func()) {}).FindSong(src, music.Track{ID: "1", Source: "src"}, "high")
	if err != nil {
		t.Fatal(err)
	}
	if err := song.SaveTo(context.Background(), path); err == nil {
		t.Error("saved a song cut short")
	}
	if b, _ := os.ReadFile(path); string(b) != "before" {
		t.Errorf("left %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left %v", entries)
	}
}

// A song stopped on its way keeps what came, and the next go asks only for
// the rest, starting anew when the source sends all of it again.
func TestSaveSongGoesOn(t *testing.T) {
	audio := []byte("0123456789abcdefghij")
	stop := make(chan struct{})
	var ranges []string
	full := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rg := r.Header.Get("Range")
		ranges = append(ranges, rg)
		var from int
		if rg != "" && !full {
			fmt.Sscanf(rg, "bytes=%d-", &from)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(audio)-1, len(audio)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(audio[from:])
			return
		}
		if len(ranges) == 1 {
			// The first comes halfway, then stalls until it's stopped.
			w.Write(audio[:8])
			w.(http.Flusher).Flush()
			<-stop
			return
		}
		w.Write(audio)
	}))
	defer srv.Close()
	defer close(stop)
	var asked int
	src := streamer{st: music.Stream{URL: srv.URL, Type: "mp3"}, asked: &asked}
	p := New(func(func()) {})
	path := filepath.Join(t.TempDir(), "song.mp3")
	save := func(ctx context.Context) error {
		song, err := p.FindSong(src, music.Track{ID: "1", Source: "src"}, "high")
		if err != nil {
			t.Fatal(err)
		}
		return song.SaveTo(ctx, path)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- save(ctx) }()
	for {
		if fi, err := os.Stat(PartPath(path)); err == nil && fi.Size() == 8 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a song stopped on its way was saved")
	}
	if b, _ := os.ReadFile(PartPath(path)); string(b) != "01234567" {
		t.Fatalf("kept %q", b)
	}
	if err := save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, audio) || ranges[1] != "bytes=8-" {
		t.Errorf("saved %q, asking for %q", b, ranges)
	}

	// A source that won't send a part sends it all, which starts anew.
	full = true
	os.WriteFile(PartPath(path), []byte("stale"), 0o644)
	if err := save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, audio) {
		t.Errorf("saved %q over what was kept", b)
	}
	if _, err := os.Stat(PartPath(path)); err == nil {
		t.Error("left the part behind")
	}
}

// A confidential stream stays in memory, is never kept in the disk cache, and
// cannot be exported as a file.
func TestConfidentialStreamNeverCachedOrSaved(t *testing.T) {
	var asked int
	src := streamer{st: music.Stream{URL: "http://127.0.0.1/x", Type: "ogg", Confidential: true}, asked: &asked}
	p := New(func(func()) {})
	p.Cache = NewCache(t.TempDir(), 1<<30)
	if f := p.Cache.part(&src.st); f != nil {
		f.Close()
		t.Fatal("allocated a cache file for a confidential stream")
	}
	if _, err := p.FindSong(src, music.Track{ID: "1", Source: "src"}, "high"); err != music.ErrUnsupported {
		t.Fatalf("FindSong on confidential stream = %v, want ErrUnsupported", err)
	}
}
