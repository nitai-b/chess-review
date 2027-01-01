package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/store"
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

// TestHistory syncs from a stand-in for chess.com that has games in each of the
// last 24 months.
func TestHistory(t *testing.T) {
	now := time.Now().UTC()
	month := func(back int) time.Time { return store.HistoryStart(back, now) }
	for name, c := range map[string]struct {
		perMonth, history int
		want              int // months fetched
		older             int // next choice, or -1
	}{
		"limited":     {20, 3, 4, 6},
		"few games":   {5, 3, 10, 12}, // 50 games take 10 months
		"very few":    {1, 3, 24, -1},
		"past a year": {3, 6, 17, 0},
		"everything":  {20, 0, 24, -1},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			fetches := 0
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/archives") {
					var list []string
					for i := 23; i >= 0; i-- {
						list = append(list, "https://x/games/"+month(i).Format("2006/01"))
					}
					json.NewEncoder(w).Encode(map[string]any{"archives": list})
					return
				}
				fetches++
				at, _ := time.Parse("2006/01", r.URL.Path[len(r.URL.Path)-7:])
				var games []chesscom.Game
				for i := range c.perMonth {
					games = append(games, chesscom.Game{URL: fmt.Sprint(at.Unix(), "-", i), PGN: "1. e4 *", EndTime: at.Unix() + int64(i), Rules: "chess",
						White: chesscom.Side{Username: "me", Result: "win"}, Black: chesscom.Side{Username: "ann", Result: "resigned"}})
				}
				json.NewEncoder(w).Encode(map[string]any{"games": games})
			}))
			defer api.Close()
			db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetHistory(ctx, c.history)
			s := &Syncer{store: db, api: &chesscom.Client{BaseURL: api.URL, HTTP: api.Client()}}
			run := func() (st SyncStatus) {
				t.Helper()
				if err := s.sync(ctx, "me", func(f func(*SyncStatus)) { f(&st) }); err != nil {
					t.Fatal(err)
				}
				return st
			}
			check := func(st SyncStatus, want, older int) {
				t.Helper()
				got := -1
				if st.Older != nil {
					got = *st.Older
				}
				if n, _ := db.Count(ctx, store.Filter{Username: "me"}); n != want*c.perMonth || got != older || st.Done != st.Total {
					t.Errorf("have %d games and %+v, older %d; want %d months, older %d", n, st, got, want, older)
				}
			}
			check(run(), c.want, c.older)
			if fetches != c.want {
				t.Errorf("fetched %d months, want %d", fetches, c.want)
			}
			// Everything that was fetched is also reviewed.
			since, err := db.Since(ctx, "me", now)
			all, _ := db.Count(ctx, store.Filter{Username: "me"})
			if n, _ := db.Count(ctx, store.Filter{Username: "me", Since: since}); err != nil || n != all {
				t.Errorf("%d of %d games to review, %v", n, all, err)
			}
			// Again adds nothing; the longest history brings the rest.
			if st := run(); st.Added != 0 {
				t.Errorf("a second sync added %d", st.Added)
			}
			db.SetHistory(ctx, 0)
			check(run(), 24, -1)
			// Going back to less keeps the games but stops their reviews.
			if c.history > 0 && c.perMonth == 20 {
				db.SetHistory(ctx, c.history)
				since, _ := db.Since(ctx, "me", now)
				if n, _ := db.Count(ctx, store.Filter{Username: "me", Since: since}); n != 80 {
					t.Errorf("%d games to review", n)
				}
				check(run(), 24, -1)
			}
		})
	}
}
