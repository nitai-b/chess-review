package main

import (
	"testing"
	"time"
)

func TestComplete(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	for _, c := range []struct {
		fetched time.Time
		want    bool
	}{{time.Time{}, false}, {day("2026-12-20"), false}, {day("2027-01-01"), false}, {day("2027-01-03"), true}} {
		if got := complete("2026/12", c.fetched); got != c.want {
			t.Errorf("%v: got %v", c.fetched, got)
		}
	}
}
