package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/review"
)

func TestOpeningFromPGN(t *testing.T) {
	for slug, want := range map[string]string{
		"Four-Knights-Game-Glek-Variation-4...Bb4-5.Bg2":           "Four Knights Game Glek Variation",
		"Closed-Sicilian-Defense-Fianchetto-Variation...5.Nge2-e6": "Closed Sicilian Defense Fianchetto Variation",
		"Modern-Defense-with-1-e4...3.Nf3-d6":                      "Modern Defense",
		"Pirc-Defense":                                             "Pirc Defense",
	} {
		if got := openingFromPGN(`[ECOUrl "https://www.chess.com/openings/` + slug + `"]`); got != want {
			t.Errorf("%s: got %q", slug, got)
		}
	}
}

func TestGames(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	side := func(name, result string) chesscom.Side {
		return chesscom.Side{Username: name, Rating: 1000, Result: result}
	}
	batch := []chesscom.Game{
		{URL: "1", PGN: "1. e4 *", EndTime: 1, Rules: "chess", TimeClass: "blitz", White: side("Me", "win"), Black: side("Ann", "resigned")},
		{URL: "2", PGN: "1. e4 *", EndTime: 2, Rules: "chess", TimeClass: "rapid", White: side("Bob", "win"), Black: side("Me", "timeout")},
		{URL: "3", PGN: "1. e4 *", EndTime: 3, Rules: "chess", TimeClass: "blitz", White: side("Bob", "agreed"), Black: side("Me", "agreed")},
		{URL: "4", PGN: "1. e4 *", EndTime: 4, Rules: "chess960", White: side("Bob", "win"), Black: side("Me", "resigned")},
	}
	for _, want := range []int{3, 0} { // a second import must add nothing
		if n, err := s.SaveMonth(ctx, "me", "2026/11", time.Now(), batch); err != nil || n != want {
			t.Fatalf("saved %d, %v; want %d", n, err, want)
		}
	}
	list := func(f Filter) (urls string) {
		t.Helper()
		f.Username, f.Limit = "me", 10
		games, total, err := s.Games(ctx, f)
		if err != nil || total != len(games) {
			t.Fatal(total, len(games), err)
		}
		for _, g := range games {
			urls += g.URL
		}
		return urls
	}
	for _, c := range []struct {
		f    Filter
		want string
	}{
		{Filter{}, "321"}, {Filter{Result: "win"}, "1"}, {Filter{Result: "loss"}, "2"}, {Filter{Result: "draw"}, "3"},
		{Filter{Color: "black", TimeClass: "blitz"}, "3"}, {Filter{Opponent: "bo"}, "32"}, {Filter{Reviewed: "yes"}, ""}, {Filter{Since: 2}, "32"},
	} {
		if got := list(c.f); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.f, got, c.want)
		}
	}
	games, _, _ := s.Games(ctx, Filter{Username: "me", Limit: 1})
	if err := s.SaveReview(ctx, games[0].ID, &review.Review{White: review.Side{Accuracy: 80}}); err != nil {
		t.Fatal(err)
	}
	if got := list(Filter{Reviewed: "yes"}); got != "3" {
		t.Errorf("reviewed: %q", got)
	}
	results, err := s.Results(ctx, Filter{Username: "me"})
	if err != nil || len(results) != 3 {
		t.Fatal(results, err)
	}
	if r := results[0]; r.Points != 0.5 || r.White || r.Opponent != "Bob" || r.ReviewedAt == 0 {
		t.Errorf("draw as Black: %+v", r)
	}
	if r := results[2]; r.Points != 1 || !r.White || r.Opponent != "Ann" || r.ReviewedAt != 0 {
		t.Errorf("win as White: %+v", r)
	}
	g, err := s.Game(ctx, games[0].ID)
	if err != nil || g.White.Accuracy == nil || *g.White.Accuracy != 80 || g.Review == nil || g.PGN == "" {
		t.Errorf("game: %+v, %v", g, err)
	}
}
