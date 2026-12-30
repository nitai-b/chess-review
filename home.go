package main

import (
	"net/http"
	"time"

	"github.com/nitai-b/chess-review/internal/patterns"
	"github.com/nitai-b/chess-review/internal/practice"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// moment is the player's costliest move of a game.
type moment struct {
	Ply  int         `json:"ply"`
	FEN  string      `json:"fen"` // after the move
	Move review.Move `json:"move"`
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	results, digests, err := s.history(ctx)
	if err != nil {
		if ctx.Err() == nil {
			fail(w, err)
		}
		return
	}
	seen, err := s.store.Practice(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	tries, err := s.store.Tries(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	_, counts := practice.Next(mistakes(results, digests, tries, ""), seen, practice.Key{}, time.Now())
	today, err := s.store.PracticeDays(ctx, time.Now())
	if err != nil {
		fail(w, err)
		return
	}
	out := map[string]any{"practice": counts, "today": today, "hanging": patterns.Hanging(online(results), digests)}
	if len(results) > 0 {
		g, err := s.store.Game(ctx, results[0].ID)
		if err != nil {
			fail(w, err)
			return
		}
		out["worst"] = worst(g, results[0].White)
		g.Review, g.PGN = nil, "" // the page only needs the outline
		out["latest"] = g
	}
	reply(w, out)
}

// online leaves out the games against the computer, which would skew habits.
func online(results []store.Result) []store.Result {
	var out []store.Result
	for _, r := range results {
		if !r.Computer {
			out = append(out, r)
		}
	}
	return out
}

// worst finds the player's costliest slip, or nil if there is none.
func worst(g store.Game, white bool) *moment {
	if g.Review == nil {
		return nil
	}
	color, at := "black", -1
	if white {
		color = "white"
	}
	for i, m := range g.Review.Moves {
		if m.Color == color && m.Class.Slip() && (at < 0 || m.Loss > g.Review.Moves[at].Loss) {
			at = i
		}
	}
	if at < 0 {
		return nil
	}
	m := &g.Review.Moves[at]
	g.Review.Explain(review.ColorOf(white), func(x review.Move) bool { return x.Number == m.Number && x.Color == color })
	return &moment{Ply: at + 1, FEN: g.Review.Positions[at+1].FEN, Move: *m}
}
