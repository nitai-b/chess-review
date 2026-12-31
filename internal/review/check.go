package review

import (
	"errors"
	"fmt"
	"strings"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/engine"
)

var classes = map[Class]bool{
	Brilliant: true, Great: true, Best: true, Excellent: true, Good: true, Book: true, Forced: true,
	Inaccuracy: true, Mistake: true, Miss: true, Blunder: true,
}

var causes = map[Cause]bool{
	"": true, AllowsMate: true, MissesMate: true, Hangs: true, AllowsTactic: true, LosesMaterial: true,
	MissesTactic: true, MissesMaterial: true, Positional: true,
}

// Known reports whether c is a cause this app gives, or none.
func (c Cause) Known() bool { return causes[c] }

// Plain reports whether s is ordinary text on one line, of at most n bytes.
func Plain(s string, n int) bool {
	return len(s) <= n && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f || r == 0xfffd })
}

// Check tells whether a review that came from outside really is one of this
// game. The rest of the app relies on what it looks at.
func (g *Game) Check(r *Review) error {
	if len(r.Moves) != len(g.Moves) || len(r.Positions) != len(g.Positions) {
		return errors.New("the review does not have the moves of the game")
	}
	if !Plain(r.Engine, 100) || r.Nodes < 0 {
		return errors.New("the review has a bad engine")
	}
	if r.Opening != nil && (!Plain(r.Opening.ECO, 10) || !Plain(r.Opening.Name, 200)) {
		return errors.New("the review has a bad opening")
	}
	for _, s := range []Side{r.White, r.Black} {
		if !within(s.Accuracy, 100) {
			return errors.New("the review has a bad accuracy")
		}
		for c, n := range s.Counts {
			if !classes[c] || n < 0 || n > len(g.Moves) {
				return errors.New("the review has bad move counts")
			}
		}
	}
	for i, p := range g.Positions {
		q := r.Positions[i]
		if q.FEN != p.String() {
			return fmt.Errorf("position %d of the review is not the one in the game", i)
		}
		if !within(q.Win, 1) || !sane(q.Score) || len(q.Lines) > 10 {
			return fmt.Errorf("position %d of the review has a bad score", i)
		}
		for _, l := range q.Lines {
			if err := CheckLine(p, l); err != nil {
				return fmt.Errorf("position %d of the review: %w", i, err)
			}
		}
	}
	for i, m := range r.Moves {
		color := "white"
		if g.Positions[i].Turn() == chess.Black {
			color = "black"
		}
		if m.SAN != g.SAN[i] || m.UCI != g.UCI[i] || m.Color != color || fmt.Sprint(m.Number) != strings.Fields(g.Positions[i].String())[5] {
			return fmt.Errorf("move %d of the review is not the one in the game", i+1)
		}
		if !classes[m.Class] || !within(m.Loss, 1) || !within(m.Accuracy, 100) {
			return fmt.Errorf("move %d of the review has a bad verdict", i+1)
		}
		for _, clock := range []*float64{m.Clock, m.Spent} {
			if clock != nil && !within(*clock, 1e8) {
				return fmt.Errorf("move %d of the review has a bad clock", i+1)
			}
		}
	}
	return nil
}

// CheckLine tells whether an engine line can be played from p.
func CheckLine(p *chess.Position, l Line) error {
	if len(l.SAN) == 0 || len(l.SAN) > 50 || l.Depth < 0 || l.Depth > 1000 || !sane(l.Score) {
		return errors.New("bad engine line")
	}
	for i, san := range l.SAN {
		if !Plain(san, 12) {
			return errors.New("bad move in an engine line")
		}
		m, err := chess.AlgebraicNotation{}.Decode(p, san)
		if err != nil || i == 0 && (chess.UCINotation{}).Encode(p, m) != l.UCI {
			return fmt.Errorf("the engine line has an illegal move %q", san)
		}
		p = p.Update(m)
	}
	return nil
}

func within(v, most float64) bool { return v >= 0 && v <= most }

func sane(s engine.Score) bool {
	return s.CP >= -1e6 && s.CP <= 1e6 && (s.Mate == nil || *s.Mate >= -1000 && *s.Mate <= 1000)
}
