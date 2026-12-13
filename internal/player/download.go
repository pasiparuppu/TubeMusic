package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bitchord/internal/music"
)

// Song is a track's audio found for the listener to keep a copy of, in a file
// of their own: kept in the cache, a file on disk, or at its source.
type Song struct {
	// Type is its file's: one of songTypes, as its source said.
	Type string
	file *os.File      // kept in the cache, or on disk
	st   *music.Stream // or else where it streams from
}

// FindSong finds track t of src at quality, to save, as the player would play
// it: kept in the cache, or as src streams it. It blocks, for src is asked; run
// it off the main thread, and close what it returns, or save it.
func (p *Player) FindSong(src music.Source, t music.Track, quality string) (*Song, error) {
	if f, st, ok := p.Cache.find(t.Source, t.ID, quality); ok {
		return &Song{Type: st.Type, file: f}, nil
	}
	if src == nil {
		return nil, errNoSource
	}
	st, err := src.Stream(t.ID, quality)
	if err != nil {
		return nil, err
	}
	if st == nil || st.URL == "" {
		return nil, music.ErrUnavailable
	}
	if st.Confidential {
		return nil, music.ErrUnsupported
	}
	s := &Song{Type: songType(st.Type), st: st}
	if path, ok := music.PathOf(st.URL); ok {
		if s.file, err = os.Open(path); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// songTypes are the types of song the app knows, which name their files.
var songTypes = []string{"mp3", "flac", "ogg", "wav", "m4a", "aac"}

// songType is the type a stream says it is, to name its file by: one the app
// knows, or else mp3, as the cache takes it. What a source sent may hold
// anything.
func songType(typ string) string {
	if typ = strings.ToLower(typ); slices.Contains(songTypes, typ) {
		return typ
	}
	return "mp3"
}

// Close lets go of the song, unsaved.
func (s *Song) Close() {
	if s.file != nil {
		s.file.Close()
	}
}

// PartPath is where a song saved to path comes in until it's all there: a
// file of its own beside path, so that one cut short leaves path as it was.
func PartPath(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".part")
}

// SaveTo writes the song to path, in place of what's there, and closes it. It
// comes into PartPath(path) first, going on from what's there already. One
// stopped by ctx keeps what came, for the next to go on from; one that went
// wrong otherwise takes it away.
func (s *Song) SaveTo(ctx context.Context, path string) error {
	defer s.Close()
	part := PartPath(path)
	f, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	err = s.copy(ctx, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part, path)
	}
	if err != nil && ctx.Err() == nil {
		os.Remove(part)
	}
	return err
}

// copy writes the song to f, going on from where f ends: from the same place
// in the file it's kept in, or by asking its source for the rest. A source
// that sends all of it again starts f anew.
func (s *Song) copy(ctx context.Context, f *os.File) error {
	at, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if s.file != nil {
		if fi, err := s.file.Stat(); err != nil || at > fi.Size() {
			at = 0
		}
		if err := restart(f, at); err != nil {
			return err
		}
		if _, err := s.file.Seek(at, io.SeekStart); err != nil {
			return err
		}
		_, err := io.Copy(f, ctxReader{ctx, s.file})
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", s.st.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", music.Agent)
	for k, v := range s.st.Headers {
		req.Header.Set(k, v)
	}
	if at > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", at))
	}
	res, err := music.HeadersStay(http.DefaultClient, req.URL.Hostname(), s.st.Headers).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case at > 0 && res.StatusCode == http.StatusPartialContent &&
		strings.HasPrefix(res.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", at)):
	case res.StatusCode == http.StatusOK:
		if err := restart(f, 0); err != nil {
			return err
		}
	default:
		return errors.New(res.Status)
	}
	_, err = io.Copy(f, res.Body)
	return err
}

// restart cuts f to its first at bytes, to write on from there.
func restart(f *os.File, at int64) error {
	if err := f.Truncate(at); err != nil {
		return err
	}
	_, err := f.Seek(at, io.SeekStart)
	return err
}

// ctxReader reads r until ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}
