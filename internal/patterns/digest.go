// Package patterns looks for habits across many reviewed games.
package patterns

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// played is one of the player's own moves, placed in the groups we compare.
type played struct {
	ply                            int // position after the move
	phase, clock, situation, piece string
	slip                           bool
	move                           review.Move
}

// Digest is what the summary needs from one review, for one side.
type Digest struct {
	moves     []played
	best, low float64 // highest and lowest win chance the player had
}

// IsSlip leaves out inaccuracies: everyone makes many, and they decide little.
func IsSlip(c review.Class) bool {
	return c == review.Mistake || c == review.Miss || c == review.Blunder
}

// Slip is one of the player's mistakes. Ply is the position after it.
type Slip struct {
	Ply   int
	Cause review.Cause
	Loss  float64
}

func (d *Digest) Slips() []Slip {
	var out []Slip
	for _, m := range d.moves {
		if m.slip {
			out = append(out, Slip{m.ply, m.move.Cause, m.move.Loss})
		}
	}
	return out
}

// Plies is how many moves the game had, up to the player's last.
func (d *Digest) Plies() int {
	if len(d.moves) == 0 {
		return 0
	}
	return d.moves[len(d.moves)-1].ply
}

func digest(r *review.Review, white bool, timeControl string) *Digest {
	color, base := "black", baseTime(timeControl)
	if white {
		color = "white"
	}
	r.Explain(review.ColorOf(white), func(m review.Move) bool { return m.Color == color && IsSlip(m.Class) })
	d := &Digest{best: 0, low: 1}
	left := base
	for i, m := range r.Moves {
		if m.Color != color || i+1 >= len(r.Positions) {
			continue
		}
		win := r.Positions[i].Win
		after := r.Positions[i+1].Win
		if !white {
			win, after = 1-win, 1-after
		}
		d.best, d.low = max(d.best, win, after), min(d.low, win, after)
		p := played{ply: i + 1, phase: phase(r.Positions[i].FEN, m.Number), situation: situation(win), piece: piece(m.SAN), slip: IsSlip(m.Class), move: m}
		if base > 0 && m.Clock != nil {
			p.clock = clock(left / base)
			left = *m.Clock
		}
		d.moves = append(d.moves, p)
	}
	return d
}

// baseTime is the starting clock in seconds, or 0 for daily games.
func baseTime(tc string) float64 {
	if strings.Contains(tc, "/") {
		return 0
	}
	s, _, _ := strings.Cut(tc, "+")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func phase(fen string, number int) string {
	board, _, _ := strings.Cut(fen, " ")
	pieces := 0
	for _, c := range board {
		if strings.ContainsRune("nbrqNBRQ", c) {
			pieces++
		}
	}
	switch {
	case pieces <= 6:
		return "endgame"
	case number <= 10:
		return "opening"
	}
	return "middlegame"
}

func clock(left float64) string {
	switch {
	case left > 0.5:
		return "plenty"
	case left > 0.25:
		return "half"
	case left > 0.1:
		return "quarter"
	}
	return "tenth"
}

func situation(win float64) string {
	switch {
	case win >= 0.7:
		return "ahead"
	case win > 0.3:
		return "level"
	}
	return "behind"
}

func piece(san string) string {
	c := rune(san[0])
	switch {
	case c == 'O':
		return "K"
	case unicode.IsUpper(c):
		return string(c)
	}
	return "P"
}

type cacheKey struct {
	id, reviewedAt int64
	white          bool
}

// Cache keeps digests in memory, since reading a review is slow next to
// adding it up. A new review of a game gets a new key.
type Cache struct {
	mu   sync.Mutex
	seen map[cacheKey]*Digest
}

// For returns the digests of the reviewed games among results, by game id.
func (c *Cache) For(ctx context.Context, s *store.Store, results []store.Result) (map[int64]*Digest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = map[cacheKey]*Digest{}
	}
	out := map[int64]*Digest{}
	for _, g := range results {
		if g.ReviewedAt == 0 {
			continue
		}
		k := cacheKey{g.ID, g.ReviewedAt, g.White}
		if c.seen[k] == nil {
			r, err := s.Review(ctx, g.ID)
			if err != nil {
				return nil, err
			}
			c.seen[k] = digest(r, g.White, g.TimeControl)
		}
		out[g.ID] = c.seen[k]
	}
	return out, nil
}
