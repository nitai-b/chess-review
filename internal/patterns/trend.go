package patterns

import (
	"math"

	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

const (
	trendGames = 20  // reviewed games that count as "lately"
	trendSure  = 1.5 // standard errors before we call it a change
)

type Span struct {
	Games int `json:"games"`
	Moves int `json:"moves"`
	Count int `json:"count"`
}

func (s Span) rate() float64 { return float64(s.Count) / float64(s.Moves) }

// Trend compares how often pieces were left hanging lately with before.
type Trend struct {
	Recent Span   `json:"recent"`
	Before Span   `json:"before"`
	Change string `json:"change"` // better, worse, same, or "" when too early to say
}

// Hanging needs results newest first.
func Hanging(results []store.Result, digests map[int64]*Digest) Trend {
	var t Trend
	for _, g := range results {
		d := digests[g.ID]
		if d == nil {
			continue
		}
		span := &t.Recent
		if t.Recent.Games == trendGames {
			span = &t.Before
		}
		span.Games++
		span.Moves += len(d.moves)
		for _, m := range d.moves {
			if m.slip && m.move.Cause == review.Hangs {
				span.Count++
			}
		}
	}
	if t.Before.Games < trendGames || t.Before.Moves == 0 || t.Recent.Moves == 0 {
		return t
	}
	// These are rare events, so a count's variance is about the count itself.
	noise := math.Sqrt(math.Max(1, float64(t.Recent.Count))/math.Pow(float64(t.Recent.Moves), 2) +
		math.Max(1, float64(t.Before.Count))/math.Pow(float64(t.Before.Moves), 2))
	switch z := (t.Recent.rate() - t.Before.rate()) / noise; {
	case z <= -trendSure:
		t.Change = "better"
	case z >= trendSure:
		t.Change = "worse"
	default:
		t.Change = "same"
	}
	return t
}
