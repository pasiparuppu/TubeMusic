package player

import (
	"slices"

	"bitchord/internal/music"
)

// The queue as the listener edits it, as the design's PlayQueueView has it:
// songs added to play next or last, which play before the rest of the queue,
// songs taken out of what is to play, and the songs played.
//
// Songs added are marked in added, by their index in the queue, for as long as
// they are to play: they sit together right after the song playing, in the
// order they were added, and the mark goes once play reaches or passes them.
// A radio's songs (the design's AutoPlay) are the rest of the queue while it
// plays.
//
// While the song playing is a remote source's, the source goes through the
// queue it was given by itself, so changing it here would only show what won't
// play: those edits do nothing then (Editable).

// historyMax is how many songs History keeps.
const historyMax = 100

// Editable reports whether the queue can be changed now: not while a remote
// source plays the song, which goes on with the queue it was given.
func (p *Player) Editable() bool { return p.remote == nil }

// PlayNext puts t right after the song playing, before the songs added
// earlier. With nothing queued, it plays t.
func (p *Player) PlayNext(t music.Track) {
	if p.startWith(t) || !p.Editable() {
		return
	}
	p.insert(p.at+1, t)
}

// PlayLast puts t after the songs added to play next, before the rest of the
// queue. With nothing queued, it plays t.
func (p *Player) PlayLast(t music.Track) {
	if p.startWith(t) || !p.Editable() {
		return
	}
	_, end := p.manualSpan()
	p.insert(end, t)
}

// PlayNow plays t at once, put in right after the song playing, so that the
// queue goes on after it as it would have. While a remote source plays, it
// plays t alone.
func (p *Player) PlayNow(t music.Track) {
	if p.startWith(t) {
		return
	}
	if !p.Editable() {
		p.PlayTrack([]music.Track{t}, 0)
		return
	}
	p.insert(p.at+1, t)
	p.loadSkipping(p.at+1, 0, stay, true, 0)
}

// startWith plays t alone if nothing is queued, and reports whether it did.
func (p *Player) startWith(t music.Track) bool {
	if len(p.order) > 0 && p.at >= 0 {
		return false
	}
	p.PlayTrack([]music.Track{t}, 0)
	return true
}

// insert puts t at k in the play order, marked as added.
func (p *Player) insert(k int, t music.Track) {
	i := len(p.queue)
	p.queue = append(p.queue[:i:i], t)
	order := make([]int, 0, len(p.order)+1)
	order = append(order, p.order[:k]...)
	order = append(order, i)
	p.order = append(order, p.order[k:]...)
	if p.added == nil {
		p.added = map[int]bool{}
	}
	p.added[i] = true
	p.edited()
}

// manualSpan returns where in the play order the songs added to play next
// begin and end.
func (p *Player) manualSpan() (start, end int) {
	start = p.at + 1
	end = start
	for end < len(p.order) && p.added[p.order[end]] {
		end++
	}
	return start, end
}

// UpNext returns the queue's indices of the songs to play after the one
// playing, in play order: those added to play next, and the rest.
func (p *Player) UpNext() (added, rest []int) {
	if p.at < 0 {
		return nil, nil
	}
	start, end := p.manualSpan()
	return p.order[start:end], p.order[end:]
}

// Remove takes the queue's songs out of what is to play. The song playing,
// and those played, stay.
func (p *Player) Remove(songs ...int) {
	if !p.Editable() || p.at < 0 {
		return
	}
	gone := map[int]bool{}
	for _, i := range songs {
		gone[i] = true
	}
	out := map[int]bool{}
	for _, i := range p.order[p.at+1:] {
		if gone[i] {
			out[i] = true
		}
	}
	if len(out) > 0 {
		p.drop(func(i int) bool { return out[i] })
	}
}

// Move puts the queue's songs, of those to play, before the song to play
// before, in the order they play now: among the songs added to play next
// if added, else among the rest of the queue. With before not there, as
// -1, they go at the end of it. The song playing and those played stay
// where they are.
func (p *Player) Move(songs []int, before int, added bool) {
	if !p.Editable() || p.at < 0 {
		return
	}
	start, end := p.manualSpan()
	moving := map[int]bool{}
	for _, i := range songs {
		moving[i] = true
	}
	var moved, manual, rest []int
	for k, i := range p.order[start:] {
		switch {
		case moving[i]:
			moved = append(moved, i)
		case start+k < end:
			manual = append(manual, i)
		default:
			rest = append(rest, i)
		}
	}
	if len(moved) == 0 {
		return
	}
	into := &rest
	if added {
		into = &manual
	}
	k := slices.Index(*into, before)
	if k < 0 {
		k = len(*into)
	}
	*into = slices.Insert(*into, k, moved...)
	order := make([]int, 0, len(p.order))
	order = append(order, p.order[:start]...)
	order = append(order, manual...)
	p.order = append(order, rest...)
	for _, i := range moved {
		if added {
			if p.added == nil {
				p.added = map[int]bool{}
			}
			p.added[i] = true
		} else {
			delete(p.added, i)
		}
	}
	p.edited()
}

// ClearUpNext takes out the songs to play after the one playing: those added
// and the rest of the queue, but not what a radio brings, which AutoPlay
// leaves.
func (p *Player) ClearUpNext() {
	if !p.Editable() || p.at < 0 {
		return
	}
	gone := map[int]bool{}
	for _, i := range p.order[p.at+1:] {
		if p.added[i] || p.radio == "" {
			gone[i] = true
		}
	}
	if len(gone) > 0 {
		p.drop(func(i int) bool { return gone[i] })
	}
}

// drop takes the songs of the queue that gone says out of it, renumbering
// the rest. The slices are new: the current track may point into the old.
func (p *Player) drop(gone func(i int) bool) {
	index := make([]int, len(p.queue))
	queue := make([]music.Track, 0, len(p.queue))
	added := map[int]bool{}
	for i, t := range p.queue {
		if gone(i) {
			index[i] = -1
			continue
		}
		index[i] = len(queue)
		if p.added[i] {
			added[len(queue)] = true
		}
		queue = append(queue, t)
	}
	order := make([]int, 0, len(p.order))
	at := p.at
	for k, i := range p.order {
		if index[i] < 0 {
			if k < p.at {
				at--
			}
			continue
		}
		order = append(order, index[i])
	}
	p.queue, p.order, p.added, p.at = queue, order, added, at
	p.edited()
}

// edited goes on from a change to what is to play: a radio near its end asks
// for more, and the next song's audio is asked for ahead again.
func (p *Player) edited() {
	p.refill()
	if p.out != nil {
		p.getAhead(p.quality())
	}
	if p.Changed != nil {
		p.Changed()
	}
}

func (p *Player) quality() string {
	if p.Quality != nil {
		return p.Quality()
	}
	return music.Qualities[len(music.Qualities)/2]
}

// settle keeps the songs added after the song playing, at order[p.at], now
// that play has moved: those it reached or passed aren't to play any more,
// and those still to play go right after it, as play may have gone back.
func (p *Player) settle() {
	if len(p.added) == 0 || p.at < 0 {
		return
	}
	for _, i := range p.order[:p.at+1] {
		delete(p.added, i)
	}
	var added, rest []int
	for _, i := range p.order[p.at+1:] {
		if p.added[i] {
			added = append(added, i)
		} else {
			rest = append(rest, i)
		}
	}
	tail := p.order[p.at+1:]
	copy(tail, added)
	copy(tail[len(added):], rest)
}

// addedAfter returns the queue's indices of the songs added that are to play,
// in order, for the order to keep them after the song playing.
func (p *Player) addedAfter() []int {
	if p.at < 0 {
		return nil
	}
	start, end := p.manualSpan()
	return append([]int(nil), p.order[start:end]...)
}

// keepAdded puts the songs added, as addedAfter kept them, right after the
// song playing, at order[p.at], wherever the order has them now.
func (p *Player) keepAdded(added []int) {
	if len(added) == 0 || p.at < 0 {
		return
	}
	in := make(map[int]bool, len(added))
	for _, i := range added {
		in[i] = true
	}
	order := make([]int, 0, len(p.order))
	for _, i := range p.order[:p.at+1] {
		if !in[i] {
			order = append(order, i)
		}
	}
	at := len(order) - 1
	order = append(order, added...)
	for _, i := range p.order[p.at+1:] {
		if !in[i] {
			order = append(order, i)
		}
	}
	p.order, p.at = order, at
}

// Stop stops the song playing and goes back to its start, as the design's
// Stop: playing again plays it from there.
func (p *Player) Stop() {
	if p.track == nil {
		return
	}
	if p.remote != nil && p.remote.started {
		if p.playing {
			p.remoteToggle()
		}
		p.remoteSeek(0)
		return
	}
	p.playing = false
	p.pending = 0
	if out := p.out; out != nil {
		// A seek on its way lands nowhere.
		p.seekGen++
		p.seeking = false
		out.Pause()
		out.Seek(0)
	}
	p.sync()
}

// History returns the songs played, the last first.
func (p *Player) History() []music.Track { return p.history }

// ClearHistory forgets the songs played.
func (p *Player) ClearHistory() {
	p.history = nil
	if p.Changed != nil {
		p.Changed()
	}
}

// remember puts t at the head of the history, as it starts to play.
func (p *Player) remember(t music.Track) {
	h := make([]music.Track, 0, min(len(p.history)+1, historyMax))
	h = append(h, t)
	p.history = append(h, p.history[:min(len(p.history), historyMax-1)]...)
}
