package practice

import (
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	now := time.Now()
	a, b, c, d := Key{9, 3}, Key{9, 11}, Key{5, 20}, Key{4, 8}
	items := []Item{{a, .2}, {b, .6}, {c, .9}, {d, .3}}

	it, n := Next(items, nil, Key{}, now)
	if it.Key != b || n != (Counts{Fresh: 4, Total: 4}) {
		t.Errorf("new: want the newest game's costliest, got %+v %+v", it, n)
	}
	if it, _ = Next(items, nil, b, now); it.Key != a {
		t.Errorf("skip: got %+v", it)
	}
	seen := map[Key]Progress{c: {Streak: 1, Due: now.Add(-time.Hour)}, d: {Streak: 3, Due: now.Add(-2 * time.Hour)}, a: {Due: now.Add(time.Minute)}}
	it, n = Next(items, seen, Key{}, now)
	if it.Key != d || n != (Counts{Due: 2, Fresh: 1, Learned: 1, Total: 4}) {
		t.Errorf("due: got %+v %+v", it, n)
	}
	if it, _ = Next(items[:1], seen, Key{}, now); it != nil {
		t.Errorf("nothing is up, got %+v", it)
	}
}

func TestAnswer(t *testing.T) {
	now := time.Now()
	p := Progress{}.Answer(true, now)
	if p.Streak != 1 || p.Due != now.Add(day) {
		t.Errorf("first: %+v", p)
	}
	for range 9 {
		p = p.Answer(true, now)
	}
	if p.Due != now.Add(60*day) {
		t.Errorf("long streak: %+v", p)
	}
	if p = p.Answer(false, now); p.Streak != 0 || p.Attempts != 11 || p.Due != now.Add(10*time.Minute) {
		t.Errorf("miss: %+v", p)
	}
}

func TestCountDays(t *testing.T) {
	now := time.Date(2026, 3, 1, 23, 0, 0, 0, time.Local)
	days := map[string]int{"2026-02-28": 2, "2026-02-27": 6, "2026-02-25": 1}
	if got := CountDays(days, now); got != (Today{0, Goal, 2}) {
		t.Errorf("before today's practice: %+v", got)
	}
	days["2026-03-01"] = 4
	if got := CountDays(days, now); got != (Today{4, Goal, 3}) {
		t.Errorf("after: %+v", got)
	}
}
