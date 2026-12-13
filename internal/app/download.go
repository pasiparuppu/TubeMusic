package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"bitchord/internal/local"
	"bitchord/internal/music"
	"bitchord/internal/player"
)

// saveSongAs asks the listener where to save a song with the native dialog,
// suggesting name in their Downloads folder, and returns the path, or "" if
// they didn't pick one. It blocks, so it runs on a goroutine; tests replace it.
var saveSongAs = func(a *app, name string) string {
	dir, _ := mygo.App.Path(mygo.PathDownloads)
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:            a.win,
		Title:             T("Download"),
		DefaultPath:       filepath.Join(dir, name),
		ButtonLabel:       T("Download"),
		CreateDirectories: true,
	})
	if err != nil {
		return ""
	}
	return path
}

// canDownload reports whether tr can be saved to a file of the listener's: a
// song its source streams for the app to play, rather than one already on disk
// or one that plays elsewhere, of a source that lets its songs be kept
// (music.Info.Download).
func (a *app) canDownload(tr *music.Track) bool {
	lib := a.trackLib(tr)
	if lib == nil || lib.id == local.ID || !lib.can("stream") || tr.Unavailable {
		return false
	}
	info := lib.src.Info()
	return info.Playback == music.PlaybackStream && info.Download
}

// maxDownloads is how many songs download at once with Simultaneous
// Downloads on; with it off, one at a time does.
const maxDownloads = 3

// downloadState is where a download of downloadJob is.
type downloadState int

const (
	downloadQueued  downloadState = iota // waiting for its turn
	downloadRunning                      // coming in
	downloadPaused                       // stopped by the listener, what came kept
)

// downloadJob is a song downloading to where the listener picked: from when
// they picked it until it's there, it fails, or they take it away. Main
// thread only.
type downloadJob struct {
	tr      music.Track
	lib     *library
	quality string
	path    string
	item    *activityItem
	state   downloadState
	// song is the song found as it was asked for, for its first go; nil to
	// find it again.
	song *player.Song
	// cancel stops the go under way; busy says its goroutine hasn't yet
	// told how it ended, so another mustn't write where it writes.
	cancel context.CancelFunc
	busy   bool
	// removed says the listener took it out of Activity.
	removed bool
}

// download saves a copy of tr where the listener picks, at the quality the
// settings say, from the cache if it's kept there; toasts and Activity say
// how it goes. It waits its turn as the settings say (pumpDownloads).
func (a *app) download(tr music.Track) {
	lib := a.trackLib(&tr)
	quality := a.settings.Quality
	item := a.downloadActivity(&tr)
	go func() {
		song, err := a.pl.FindSong(lib.src, tr, quality)
		if err != nil {
			a.post(func() { a.downloadFailed(item, lib, err, func() { a.download(tr) }) })
			return
		}
		path := saveSongAs(a, songFileName(&tr, song.Type))
		if path == "" {
			song.Close()
			a.post(func() { a.dropActivity(item) })
			return
		}
		a.post(func() {
			if !slices.Contains(a.activity, item) {
				// Taken out of Activity while the place was picked.
				song.Close()
				return
			}
			j := &downloadJob{tr: tr, lib: lib, quality: quality, path: path, item: item, song: song}
			item.dl = j
			a.downloads = append(a.downloads, j)
			a.toast = T("Downloading…")
			a.pumpDownloads()
		})
	}()
}

// downloadFailed shows item as failed for err, with retry to try again.
func (a *app) downloadFailed(item *activityItem, lib *library, err error, retry func()) {
	a.actionFailed(lib, err, T("Couldn't download this song"))
	item.state, item.detail, item.retry = activityFailed, T("Couldn't download this song"), retry
}

// downloadLimit is how many downloads may come in at once.
func (a *app) downloadLimit() int {
	if a.settings.SimultaneousDownloads {
		return maxDownloads
	}
	return 1
}

// pumpDownloads starts the downloads waiting their turn, oldest first, as
// many as downloadLimit leaves room for. One still stopping takes its room
// until it has.
func (a *app) pumpDownloads() {
	busy := 0
	for _, j := range a.downloads {
		if j.busy {
			busy++
		}
	}
	for _, j := range a.downloads {
		if busy >= a.downloadLimit() {
			return
		}
		if j.state == downloadQueued && !j.busy {
			a.startDownload(j)
			busy++
		}
	}
}

// startDownload starts j coming in, going on from what came before it was
// paused.
func (a *app) startDownload(j *downloadJob) {
	ctx, cancel := context.WithCancel(context.Background())
	j.state, j.busy, j.cancel = downloadRunning, true, cancel
	j.item.state, j.item.detail = activityInProgress, T("Downloading…")
	song := j.song
	j.song = nil
	src, tr, quality, path := j.lib.src, j.tr, j.quality, j.path
	go func() {
		var err error
		if song == nil {
			song, err = a.pl.FindSong(src, tr, quality)
		}
		if err == nil {
			err = song.SaveTo(ctx, path)
		}
		a.post(func() { a.downloadEnded(j, ctx, err) })
	}()
}

// downloadEnded takes in how a go of j ended, with err, as ctx stopped it
// or not, and starts what waited for it.
func (a *app) downloadEnded(j *downloadJob, ctx context.Context, err error) {
	j.busy = false
	j.cancel()
	switch {
	case j.removed:
		if err != nil {
			os.Remove(player.PartPath(j.path))
		}
	case err == nil:
		a.dropDownload(j)
		a.toast = Tf("Downloaded %s", j.tr.Name)
		j.item.state, j.item.detail = activityCompleted, filepath.Base(j.path)
	case ctx.Err() != nil:
		// Paused: it waits for Resume.
	default:
		a.dropDownload(j)
		a.downloadFailed(j.item, j.lib, err, func() { a.requeueDownload(j) })
	}
	a.pumpDownloads()
}

// requeueDownload lists j in Activity again, to wait its turn, after it
// failed and Retry took it out.
func (a *app) requeueDownload(j *downloadJob) {
	j.item = a.downloadActivity(&j.tr)
	j.item.dl = j
	j.state = downloadQueued
	a.downloads = append(a.downloads, j)
	a.pumpDownloads()
}

// dropDownload takes j out of the downloads to come.
func (a *app) dropDownload(j *downloadJob) {
	a.downloads = slices.DeleteFunc(a.downloads, func(x *downloadJob) bool { return x == j })
}

// pauseDownload stops j where it is, keeping what came, until it's
// resumed.
func (a *app) pauseDownload(j *downloadJob) {
	if j.state == downloadPaused {
		return
	}
	if j.state == downloadRunning {
		j.cancel()
	}
	j.state = downloadPaused
	j.item.state, j.item.detail = activityPaused, T("Paused")
	a.pumpDownloads()
}

// resumeDownload lets j wait its turn again, to go on from where it was
// paused.
func (a *app) resumeDownload(j *downloadJob) {
	if j.state != downloadPaused {
		return
	}
	j.state = downloadQueued
	j.item.state, j.item.detail = activityWaiting, j.tr.ArtistNames()
	a.pumpDownloads()
}

// pauseAllDownloads and resumeAllDownloads are Pause All and Resume All.
func (a *app) pauseAllDownloads() {
	for _, j := range slices.Clone(a.downloads) {
		a.pauseDownload(j)
	}
}

func (a *app) resumeAllDownloads() {
	for _, j := range slices.Clone(a.downloads) {
		a.resumeDownload(j)
	}
}

// removeDownload stops j for good, taking away what came of it, unless it's
// all there.
func (a *app) removeDownload(j *downloadJob) {
	j.removed = true
	a.dropDownload(j)
	if j.song != nil {
		j.song.Close()
		j.song = nil
	}
	switch {
	case j.busy:
		// What came goes once it has stopped (downloadEnded).
		j.cancel()
	case j.item.state != activityCompleted:
		os.Remove(player.PartPath(j.path))
	}
	a.pumpDownloads()
}

// songFileName names the file of a song of type ext as its credits read,
// "Artists - Title.ext", with what no file name may hold taken out.
func songFileName(tr *music.Track, ext string) string {
	name := tr.Name
	if artists := tr.ArtistNames(); artists != "" {
		name = artists + " - " + name
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	// Most systems take 255 bytes, with room left for the extension.
	for len(name) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	// Windows drops a trailing dot or space, and a leading dot hides the file.
	name = strings.Trim(name, ". ")
	if name == "" {
		name = T("Song")
	}
	return name + "." + ext
}
