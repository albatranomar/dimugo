package player

import (
	"errors"
	"math/rand/v2"
	"slices"

	"github.com/albatranomar/dimugo/internal/source"
)

// Enqueue adds tracks to the end of the queue and starts playing if idle. It
// returns the position of the first one, where 0 means it plays now.
func (p *Player) Enqueue(tracks ...source.Track) (position int, err error) {
	err = p.do(func() {
		position = p.add(tracks)
		p.queueChanged()
	})
	return position, err
}

// add puts tracks in the queue and returns the position of the first one.
func (p *Player) add(tracks []source.Track) (position int) {
	position = len(p.queue)
	if p.fair {
		for i, t := range tracks {
			var at int
			if p.queue, at = insertFair(p.queue, t); i == 0 {
				position = at
			}
		}
	} else {
		p.queue = append(p.queue, tracks...)
	}
	if p.state != Idle {
		position++
	}
	return position
}

// queueChanged starts playing if idle and tells everyone about the change.
func (p *Player) queueChanged() {
	if p.state == Idle && len(p.queue) > 0 {
		p.failure = nil
		p.advance()
	} else {
		p.prefetch()
	}
	p.opts.OnChange()
}

// EnqueueNext adds tracks to the front of the queue. It returns 0 if the
// first one plays now and 1 otherwise.
func (p *Player) EnqueueNext(tracks ...source.Track) (position int, err error) {
	err = p.do(func() {
		if p.state != Idle {
			position = 1
		}
		p.queue = slices.Insert(p.queue, 0, tracks...)
		p.queueChanged()
	})
	return position, err
}

// Remove takes the song at a position, counted from 1, out of the queue. If
// owner is not 0, it only removes a song that owner asked for, and otherwise
// returns the song with removed unset.
func (p *Player) Remove(position int, owner uint64) (t source.Track, removed bool, err error) {
	e := p.do(func() {
		if position < 1 || position > len(p.queue) {
			err = ErrPosition
			return
		}
		t = p.queue[position-1]
		if removed = owner == 0 || t.Requester == owner; removed {
			p.queue = slices.Delete(p.queue, position-1, position)
			p.queueChanged()
		}
	})
	return t, removed, errors.Join(e, err)
}

// RemoveBy removes every song a person asked for and returns how many.
func (p *Player) RemoveBy(requester uint64) (removed int, err error) {
	err = p.do(func() {
		before := len(p.queue)
		p.queue = slices.DeleteFunc(p.queue, func(t source.Track) bool { return t.Requester == requester })
		removed = before - len(p.queue)
		p.queueChanged()
	})
	return removed, err
}

// Move moves the song at one position to another, both counted from 1.
func (p *Player) Move(from, to int) (t source.Track, err error) {
	e := p.do(func() {
		if from < 1 || from > len(p.queue) || to < 1 || to > len(p.queue) {
			err = ErrPosition
			return
		}
		t = p.queue[from-1]
		p.queue = slices.Insert(slices.Delete(p.queue, from-1, from), to-1, t)
		p.queueChanged()
	})
	return t, errors.Join(e, err)
}

// Shuffle mixes the songs one person asked for, or the whole queue if
// requester is 0, and returns how many songs that is.
func (p *Player) Shuffle(requester uint64) (songs int, err error) {
	err = p.do(func() {
		songs = shuffle(p.queue, requester)
		p.queueChanged()
	})
	return songs, err
}

// SetFair turns taking turns between requesters on or off.
func (p *Player) SetFair(fair bool) error {
	return p.do(func() {
		if fair && !p.fair {
			p.queue = fairly(p.queue)
		}
		p.fair = fair
		p.queueChanged()
	})
}

// insertFair adds t so that people take turns: it goes after the requester's
// last song, at the first point where someone else would get a second turn.
func insertFair(queue []source.Track, t source.Track) (_ []source.Track, index int) {
	for i, q := range slices.Backward(queue) {
		if q.Requester == t.Requester {
			index = i + 1
			break
		}
	}
	seen := map[uint64]bool{}
	for index < len(queue) && !seen[queue[index].Requester] {
		seen[queue[index].Requester] = true
		index++
	}
	return slices.Insert(queue, index, t), index
}

// fairly reorders a queue so that people take turns.
func fairly(queue []source.Track) []source.Track {
	out := make([]source.Track, 0, len(queue))
	for _, t := range queue {
		out, _ = insertFair(out, t)
	}
	return out
}

// shuffle mixes the songs of one requester among their own places in the
// queue, or all songs if requester is 0, and returns how many that is.
func shuffle(queue []source.Track, requester uint64) int {
	var places []int
	for i, t := range queue {
		if requester == 0 || t.Requester == requester {
			places = append(places, i)
		}
	}
	rand.Shuffle(len(places), func(i, j int) {
		a, b := places[i], places[j]
		queue[a], queue[b] = queue[b], queue[a]
	})
	return len(places)
}
