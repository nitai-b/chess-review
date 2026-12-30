// Package review turns a PGN and an engine into an annotated game.
package review

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/openings"
)

// Class is the verdict on a move.
type Class string

const (
	Brilliant  Class = "brilliant"
	Great      Class = "great"
	Best       Class = "best"
	Excellent  Class = "excellent"
	Good       Class = "good"
	Book       Class = "book"
	Forced     Class = "forced"
	Inaccuracy Class = "inaccuracy"
	Mistake    Class = "mistake"
	Miss       Class = "miss"
	Blunder    Class = "blunder"
)

// Cause groups slips by what went wrong.
type Cause string

const (
	AllowsMate     Cause = "allows-mate"
	MissesMate     Cause = "misses-mate"
	LosesMaterial  Cause = "loses-material"
	MissesMaterial Cause = "misses-material"
	Positional     Cause = "positional"
)

// Win chance given up before a move drops to the next class.
const (
	excellentLoss  = 0.02
	goodLoss       = 0.05
	inaccuracyLoss = 0.10
	mistakeLoss    = 0.20
)

// Line is an engine line in readable form, scored from White's side.
type Line struct {
	Score engine.Score `json:"score"`
	Depth int          `json:"depth"`
	UCI   string       `json:"uci"` // first move
	SAN   []string     `json:"san"`
}

// Position is one position of the game and what the engine thinks of it.
type Position struct {
	FEN   string       `json:"fen"`
	Score engine.Score `json:"score"` // White's side
	Win   float64      `json:"win"`   // White's win chance, 0 to 1
	Lines []Line       `json:"lines"`
}

// Move leads from Positions[i] to Positions[i+1].
type Move struct {
	SAN      string   `json:"san"`
	UCI      string   `json:"uci"`
	Color    string   `json:"color"`
	Number   int      `json:"number"`
	Class    Class    `json:"class"`
	Loss     float64  `json:"loss"`
	Accuracy float64  `json:"accuracy"`
	Note     string   `json:"note"`
	Cause    Cause    `json:"cause,omitempty"` // why it was a slip
	Clock    *float64 `json:"clock,omitempty"` // seconds left
	Spent    *float64 `json:"spent,omitempty"` // seconds used
}

type Side struct {
	Accuracy float64       `json:"accuracy"`
	Counts   map[Class]int `json:"counts"`
}

type Review struct {
	Engine    string            `json:"engine"`
	Nodes     int               `json:"nodes"`
	Opening   *openings.Opening `json:"opening"`
	Positions []Position        `json:"positions"`
	Moves     []Move            `json:"moves"`
	White     Side              `json:"white"`
	Black     Side              `json:"black"`
}

// Game is a parsed game, before any engine work.
type Game struct {
	Positions []*chess.Position
	Moves     []*chess.Move
	SAN       []string
	UCI       []string
	clocks    []*float64
	increment float64
	live      bool
}

func Parse(pgn string) (*Game, error) {
	opt, err := chess.PGN(strings.NewReader(pgn))
	if err != nil {
		return nil, fmt.Errorf("read PGN: %w", err)
	}
	g := chess.NewGame(opt)
	hist := g.MoveHistory()
	if len(hist) == 0 {
		return nil, errors.New("this game has no moves")
	}
	out := &Game{Positions: []*chess.Position{hist[0].PrePosition}}
	tc := g.GetTagPair("TimeControl")
	out.live = tc != "" && !strings.Contains(tc, "/")
	if _, inc, ok := strings.Cut(tc, "+"); ok {
		out.increment, _ = strconv.ParseFloat(inc, 64)
	}
	for _, h := range hist {
		out.Positions = append(out.Positions, h.PostPosition)
		out.Moves = append(out.Moves, h.Move)
		out.SAN = append(out.SAN, chess.AlgebraicNotation{}.Encode(h.PrePosition, h.Move))
		out.UCI = append(out.UCI, chess.UCINotation{}.Encode(h.PrePosition, h.Move))
		var clock *float64
		if s, ok := h.Move.GetCommand("clk"); ok && out.live {
			clock = parseClock(s)
		}
		out.clocks = append(out.clocks, clock)
	}
	return out, nil
}

func parseClock(s string) *float64 {
	total := 0.0
	for _, part := range strings.Split(strings.TrimSpace(s), ":") {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return nil
		}
		total = total*60 + v
	}
	return &total
}

// spent is the time used on move i, from the same player's previous clock.
func (g *Game) spent(i int) *float64 {
	if i < 2 || g.clocks[i] == nil || g.clocks[i-2] == nil {
		return nil
	}
	s := math.Round(max(0, *g.clocks[i-2]-*g.clocks[i]+g.increment)*10) / 10
	return &s
}

// Run analyses every position, sharing them out between the engines, and calls
// progress after each one.
func (g *Game) Run(ctx context.Context, engines []*engine.Engine, nodes int, progress func(done, total int)) (*Review, error) {
	total := len(g.Positions)
	results := make([][]engine.Line, total)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var next, done atomic.Int64
	var wg sync.WaitGroup
	for _, e := range engines {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= total || ctx.Err() != nil {
					return
				}
				lines, err := g.analyse(ctx, e, i, nodes)
				if err != nil {
					cancel(fmt.Errorf("position %d: %w", i, err))
					return
				}
				results[i] = lines
				progress(int(done.Add(1)), total)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	return g.annotate(results, engines[0].Name, nodes), nil
}

func (g *Game) analyse(ctx context.Context, e *engine.Engine, i, nodes int) ([]engine.Line, error) {
	if _, over := g.finished(i); over {
		return nil, nil
	}
	lines, err := e.Analyse(ctx, g.Positions[0].String(), g.UCI[:i], nodes, 2)
	if err == nil && len(lines) == 0 {
		err = errors.New("engine returned no line")
	}
	return lines, err
}

// finished scores positions where the game is over by rule, for the side to move.
func (g *Game) finished(i int) (engine.Score, bool) {
	p := g.Positions[i]
	switch p.Status() {
	case chess.Checkmate:
		zero := 0
		return engine.Score{Mate: &zero}, true
	case chess.Stalemate, chess.InsufficientMaterial:
		return engine.Score{}, true
	}
	if i != len(g.Positions)-1 {
		return engine.Score{}, false
	}
	// A repetition or fifty-move draw only ends the game if it stopped here.
	seen := 0
	for _, q := range g.Positions {
		if samePosition(p, q) {
			seen++
		}
	}
	return engine.Score{}, seen >= 3 || p.HalfMoveClock() >= 100
}

func samePosition(a, b *chess.Position) bool {
	x, y := strings.Fields(a.String()), strings.Fields(b.String())
	return x[0] == y[0] && x[1] == y[1] && x[2] == y[2]
}

func (g *Game) annotate(results [][]engine.Line, name string, nodes int) *Review {
	r := &Review{
		Engine: name, Nodes: nodes,
		White: Side{Counts: map[Class]int{}}, Black: Side{Counts: map[Class]int{}},
	}

	wins := make([]float64, len(g.Positions))
	for i, p := range g.Positions {
		score, over := g.finished(i)
		if !over {
			score = results[i][0].Score
		}
		win := winChance(score)
		if p.Turn() == chess.Black {
			score, win = score.Neg(), 1-win
		}
		wins[i] = win
		r.Positions = append(r.Positions, Position{
			FEN: p.String(), Score: score, Win: win, Lines: Readable(p, results[i], 10),
		})
	}

	inBook := true
	prevLoss := 0.0
	for i, m := range g.Moves {
		before, after := g.Positions[i], g.Positions[i+1]
		white := before.Turn() == chess.White
		winBefore, winAfter := wins[i], wins[i+1]
		mv := Move{SAN: g.SAN[i], UCI: g.UCI[i], Color: "white", Clock: g.clocks[i], Spent: g.spent(i)}
		mv.Number, _ = strconv.Atoi(strings.Fields(before.String())[5])
		side := &r.White
		if !white {
			winBefore, winAfter = 1-winBefore, 1-winAfter
			mv.Color, side = "black", &r.Black
		}

		isBest := len(results[i]) > 0 && results[i][0].PV[0] == g.UCI[i]
		if !isBest {
			mv.Loss = max(0, winBefore-winAfter)
		}
		mv.Accuracy = moveAccuracy(winBefore, winAfter)
		if isBest {
			mv.Accuracy = 100
		}

		var named *openings.Opening
		if inBook {
			named, inBook = openings.Lookup(after)
			if named != nil {
				r.Opening = named
			}
		}
		mv.Class = classify(before, after, m, results[i], isBest, inBook, mv.Loss, prevLoss, winAfter)
		mv.Note, mv.Cause = g.note(i, mv, results, r.Opening)
		side.Counts[mv.Class]++
		prevLoss = mv.Loss
		r.Moves = append(r.Moves, mv)
	}

	r.White.Accuracy, r.Black.Accuracy = gameAccuracy(wins, g.Positions[0].Turn() == chess.White)
	return r
}

func classify(before, after *chess.Position, m *chess.Move, lines []engine.Line, isBest, inBook bool, loss, prevLoss, winAfter float64) Class {
	if inBook && loss < inaccuracyLoss {
		return Book
	}
	if len(before.ValidMoves()) == 1 {
		return Forced
	}
	switch {
	case loss > goodLoss:
		// The opponent had just slipped and the chance was handed back.
		if loss >= inaccuracyLoss && prevLoss >= inaccuracyLoss && winAfter >= 0.4 {
			return Miss
		}
		switch {
		case loss < inaccuracyLoss:
			return Inaccuracy
		case loss < mistakeLoss:
			return Mistake
		}
		return Blunder
	case loss > excellentLoss:
		return Good
	}

	second := 0.0 // win chance had the best move not existed
	if len(lines) > 1 {
		second = winChance(lines[1].Score)
	}
	if winAfter >= 0.5 && second < 0.97 && sacrificed(before, after, m) >= 2 {
		return Brilliant
	}
	if !isBest {
		return Excellent
	}
	// The only good move, unless it just takes something that was hanging.
	if after.Status() != chess.Checkmate && len(lines) > 1 && winChance(lines[0].Score)-second >= 0.15 && exchange(before, m.S2()) == 0 {
		return Great
	}
	return Best
}

// note explains the verdict in a sentence and, for a slip, names its cause.
func (g *Game) note(i int, mv Move, results [][]engine.Line, opening *openings.Opening) (string, Cause) {
	switch mv.Class {
	case Book:
		if opening != nil {
			return opening.Name + ".", ""
		}
		return "A known opening move.", ""
	case Forced:
		return "The only legal move.", ""
	case Brilliant:
		return "Gives up material, and it works.", ""
	case Great:
		return "The only good move here.", ""
	case Best:
		return "The engine's first choice.", ""
	case Excellent:
		return "As good as the best move, or very close.", ""
	case Good:
		return "Fine, though there was something slightly better.", ""
	}

	best, reply := results[i][0], results[i+1]
	var now engine.Score // for the player who moved
	if len(reply) > 0 {
		now = reply[0].Score.Neg()
	}
	if now.Mate != nil && *now.Mate < 0 {
		return fmt.Sprintf("Allows mate in %d.", -*now.Mate), AllowsMate
	}
	if best.Score.Mate != nil && *best.Score.Mate > 0 && (now.Mate == nil || *now.Mate < 0) {
		return fmt.Sprintf("Misses mate in %d.", *best.Score.Mate), MissesMate
	}
	mover := g.Positions[i].Turn()
	start := balance(g.Positions[i], mover)
	ideal := settled(g.Positions[i], best.PV, mover, 1)
	if len(reply) > 0 {
		// Material that was lost anyway is not this move's fault.
		if lost := min(start, ideal) - settled(g.Positions[i+1], reply[0].PV, mover, 0); lost > 0 {
			san := Readable(g.Positions[i+1], reply[:1], 1)[0].SAN[0]
			return fmt.Sprintf("Loses %s after %s.", points(lost), san), LosesMaterial
		}
	}
	if won := ideal - start; won > 0 {
		return fmt.Sprintf("Misses a chance to win %s.", points(won)), MissesMaterial
	}
	switch {
	case winChance(best.Score) >= 0.7 && winChance(now) < 0.7:
		return "Lets a clear advantage slip.", Positional
	case winChance(now) < 0.3 && winChance(best.Score) >= 0.3:
		return "Hands over a clear advantage.", Positional
	}
	return "Gives the opponent an easier game.", Positional
}

func points(n int) string {
	if n == 1 {
		return "a pawn"
	}
	return fmt.Sprintf("about %d points of material", n)
}

// settled plays a line and returns the material balance for c at the last
// quiet point within eight plies: c has just moved and the line's next move is
// not a capture. first is 1 when c makes the line's first move, else 0.
func settled(p *chess.Position, pv []string, c chess.Color, first int) int {
	out := balance(p, c)
	for n, uci := range pv {
		m, err := chess.UCINotation{}.Decode(p, uci)
		if err != nil || n >= 9 {
			break
		}
		capture := p.Board().Piece(m.S2()) != chess.NoPiece
		if n > 0 && n%2 == first && !capture {
			out = balance(p, c)
		}
		p = p.Update(m)
	}
	return out
}

// Readable converts engine lines to SAN and to White's point of view.
func Readable(p *chess.Position, lines []engine.Line, plies int) []Line {
	out := make([]Line, 0, len(lines))
	for _, l := range lines {
		r := Line{Score: l.Score, Depth: l.Depth, UCI: l.PV[0], SAN: []string{}}
		if p.Turn() == chess.Black {
			r.Score = l.Score.Neg()
		}
		q := p
		for _, uci := range l.PV[:min(plies, len(l.PV))] {
			m, err := chess.UCINotation{}.Decode(q, uci)
			if err != nil {
				break
			}
			r.SAN = append(r.SAN, chess.AlgebraicNotation{}.Encode(q, m))
			q = q.Update(m)
		}
		if len(r.SAN) > 0 {
			out = append(out, r)
		}
	}
	return out
}
