// Package practice decides which of the player's mistakes to show next, using
// growing intervals between repeats.
package practice

import (
	"cmp"
	"slices"
	"time"
)

// Key names a position: the one before the move that led to Ply.
type Key struct {
	GameID int64
	Ply    int
}

type Progress struct {
	Streak   int // times solved in a row
	Attempts int
	Due      time.Time
}

const (
	learned = 3 // streak from which a position counts as learned
	day     = 24 * time.Hour
)

var intervals = []time.Duration{day, 3 * day, 7 * day, 21 * day, 60 * day}

// Answer returns the progress after an attempt. A miss comes back soon.
func (p Progress) Answer(solved bool, now time.Time) Progress {
	p.Attempts++
	if !solved {
		p.Streak, p.Due = 0, now.Add(10*time.Minute)
		return p
	}
	p.Streak++
	p.Due = now.Add(intervals[min(p.Streak, len(intervals))-1])
	return p
}

// Item is a position that can be practised.
type Item struct {
	Key
	Loss float64
}

type Counts struct {
	Due     int `json:"due"`   // seen before and up for a repeat
	Fresh   int `json:"fresh"` // never tried
	Learned int `json:"learned"`
	Total   int `json:"total"`
}

// Next picks a position: repeats that are due first, longest overdue leading,
// then new ones. Items must come newest game first; within a game the
// costliest mistake leads. skip is left out so the same position does not
// come twice running. It returns nil when nothing is up.
func Next(items []Item, seen map[Key]Progress, skip Key, now time.Time) (*Item, Counts) {
	c := Counts{Total: len(items)}
	var due, fresh []Item
	for _, it := range items {
		p, tried := seen[it.Key]
		if tried && p.Streak >= learned {
			c.Learned++
		}
		switch {
		case !tried:
			c.Fresh++
			if it.Key != skip {
				fresh = append(fresh, it)
			}
		case !p.Due.After(now):
			c.Due++
			if it.Key != skip {
				due = append(due, it)
			}
		}
	}
	if len(due) > 0 {
		first := slices.MinFunc(due, func(a, b Item) int { return seen[a.Key].Due.Compare(seen[b.Key].Due) })
		return &first, c
	}
	if len(fresh) == 0 {
		return nil, c
	}
	best := fresh[0]
	for _, it := range fresh {
		if it.GameID != best.GameID {
			break
		}
		if cmp.Compare(it.Loss, best.Loss) > 0 {
			best = it
		}
	}
	return &best, c
}

// Goal is how many positions make a good day.
const Goal = 5

type Today struct {
	Done   int `json:"done"`
	Goal   int `json:"goal"`
	Streak int `json:"streak"` // days in a row with practice
}

// CountDays reads answers per local date. A day not yet practised does not
// break the streak until it is over.
func CountDays(answers map[string]int, now time.Time) Today {
	t := Today{Done: answers[now.Format(time.DateOnly)], Goal: Goal}
	d := now
	if t.Done == 0 {
		d = d.AddDate(0, 0, -1)
	}
	for answers[d.Format(time.DateOnly)] > 0 {
		t.Streak++
		d = d.AddDate(0, 0, -1)
	}
	return t
}
