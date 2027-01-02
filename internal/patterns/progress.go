package patterns

import (
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// Played is what the Progress page needs to know about a game.
type Played struct {
	ID        int64    `json:"id"`
	EndTime   int64    `json:"endTime"`
	TimeClass string   `json:"timeClass"`
	Rated     bool     `json:"rated"`
	Rating    int      `json:"rating"` // after the game
	Opponent  string   `json:"opponent"`
	Points    float64  `json:"points"`
	Accuracy  *float64 `json:"accuracy"` // nil without a review
	Blunders  int      `json:"blunders"`
}

// Progress needs results newest first, and returns the games oldest first.
func Progress(results []store.Result, digests map[int64]*Digest) []Played {
	out := make([]Played, len(results))
	for i, g := range results {
		p := Played{ID: g.ID, EndTime: g.EndTime, TimeClass: g.TimeClass, Rated: g.Rated, Rating: g.Rating, Opponent: g.Opponent, Points: g.Points}
		if d := digests[g.ID]; d != nil {
			p.Accuracy = g.Accuracy
			for _, m := range d.moves {
				if m.move.Class == review.Blunder {
					p.Blunders++
				}
			}
		}
		out[len(out)-1-i] = p
	}
	return out
}
