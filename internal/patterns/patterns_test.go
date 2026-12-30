package patterns

import (
	"testing"

	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestFamily(t *testing.T) {
	for in, want := range map[string]string{
		"Sicilian Defense Najdorf Variation":        "Sicilian Defense",
		"Queens Gambit Declined Exchange Variation": "Queens Gambit Declined",
		"Ruy Lopez Opening Morphy Defense":          "Ruy Lopez Opening",
		"Four Knights Game":                         "Four Knights Game",
		"Undefined":                                 "Unnamed opening",
		"":                                          "Unnamed opening",
	} {
		if got := family(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestSummarise(t *testing.T) {
	sec := func(v float64) *float64 { return &v }
	one := 1
	mated := []review.Line{{Score: engine.Score{Mate: &one}, UCI: "a1a8", SAN: []string{"Ra8+"}}}
	full, rooks := "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1", "4k3/8/8/8/8/8/7r/R3K3 b - - 0 40"
	// Black is winning, then throws it away with little time left.
	rev := &review.Review{
		Positions: []review.Position{{FEN: full, Win: .5}, {FEN: full, Win: .5}, {FEN: rooks, Win: .5}, {FEN: rooks, Win: .1}, {FEN: rooks, Win: .9, Lines: mated}},
		Moves: []review.Move{
			{SAN: "e4", Color: "white", Number: 1, Class: review.Book, Clock: sec(60)},
			{SAN: "e5", Color: "black", Number: 1, Class: review.Book, Clock: sec(5)},
			{SAN: "Ra2", Color: "white", Number: 40, Class: review.Blunder, Loss: .4, Clock: sec(50)},
			{SAN: "Rh8", UCI: "h2h8", Color: "black", Number: 40, Class: review.Blunder, Loss: .8, Clock: sec(4)},
		},
	}
	acc := 70.0
	results := []store.Result{
		{ID: 1, Points: 0, Opening: "Sicilian Defense Najdorf", TimeControl: "60", Accuracy: &acc, ReviewedAt: 1, Opponent: "Ann"},
		{ID: 2, Points: 0, Opening: "Sicilian Defense"}, {ID: 3, Points: .5, Opening: "Sicilian Defense Closed"},
		{ID: 4, Points: 1, Opening: "French Defense"}, {ID: 5, Points: 1, Opening: "French Defense"}, {ID: 6, Points: 1, Opening: "French Defense"},
		{ID: 7, Points: 1, Opening: "French Defense", White: true},
	}
	r := Summarise(results, map[int64]*Digest{1: digest(rev, false, "60")})

	if r.Games != 7 || r.Wins != 4 || r.Draws != 1 || r.Losses != 2 || r.Reviewed != 1 || *r.Accuracy != 70 {
		t.Errorf("totals: %+v", r)
	}
	if r.Moves != 2 || r.Slips != 1 {
		t.Errorf("only Black's moves count: %d moves, %d slips", r.Moves, r.Slips)
	}
	if r.Winning != (Conversion{1, 0}) || r.Losing != (Conversion{1, 0}) {
		t.Errorf("conversions: %+v %+v", r.Winning, r.Losing)
	}
	if len(r.Openings) != 2 || r.Openings[0].Name != "Sicilian Defense" || r.Openings[0].Games != 3 {
		t.Errorf("openings: %+v", r.Openings)
	}
	for name, got := range map[string]Group{"endgame": r.Phase[2], "ahead": r.Situation[0], "tenth": r.Clock[3], "R": r.Piece[3]} {
		if got != (Group{name, 1, 1}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if r.Causes[0] != (Cause{review.AllowsMate, 1}) || len(r.Worst) != 1 || r.Worst[0].Ply != 4 || r.Worst[0].Opponent != "Ann" {
		t.Errorf("slips: %+v %+v", r.Causes, r.Worst)
	}
}

func TestSummariseNothing(t *testing.T) {
	if r := Summarise(nil, nil); r.Games != 0 || r.Accuracy != nil || r.Openings == nil {
		t.Errorf("%+v", r)
	}
}
