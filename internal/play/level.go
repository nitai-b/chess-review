// Package play has the rules and the opponent for games against the computer.
package play

import (
	"math"
	"math/rand/v2"

	"github.com/nitai-b/chess-review/internal/engine"
)

// Level is how well the computer plays. Stockfish's own limits stop far above
// a beginner, so here it rates every legal move and one is drawn from those,
// good ones more often. Someone who errs is mostly a little off and now and
// then badly, hence the two parts.
type Level struct {
	Name  string `json:"name"`
	About string `json:"about"`
	// Nodes is how much it looks at, over all moves. Little means it misses
	// deeper threats, as people do.
	Nodes int `json:"-"`
	// Slack is how many centipawns worse a move can be and still be common.
	// Without any it always plays the best move.
	Slack float64 `json:"-"`
	// Lapse is the share of moves made carelessly, which allows blunders.
	Lapse float64 `json:"-"`
}

const careless = 250 // the slack of a careless move

// chances returns how likely each line's move is to be played.
func (l Level) chances(lines []engine.Line) []float64 {
	out := make([]float64, len(lines))
	if l.Slack == 0 {
		out[0] = 1
		return out
	}
	add := func(slack, share float64) {
		sum := 0.0
		weights := make([]float64, len(lines))
		for i := range lines {
			weights[i] = math.Exp(-(points(lines[0].Score) - points(lines[i].Score)) / slack)
			sum += weights[i]
		}
		for i := range out {
			out[i] += share * weights[i] / sum
		}
	}
	add(l.Slack, 1-l.Lapse)
	if l.Lapse > 0 {
		add(careless, l.Lapse)
	}
	return out
}

// points flattens a score to centipawns. A mate counts as a lot, and beyond
// that being further ahead makes no difference.
func points(s engine.Score) float64 {
	const most = 1500
	switch {
	case s.Mate == nil:
		return float64(min(most, max(-most, s.CP)))
	case *s.Mate > 0:
		return most + 500 - float64(min(*s.Mate, 50))
	}
	return -most - 500 - float64(max(*s.Mate, -50))
}

// Pick chooses a move from the engine's lines for all legal moves, best first.
func (l Level) Pick(lines []engine.Line) string {
	at := rand.Float64()
	for i, c := range l.chances(lines) {
		if at -= c; at < 0 {
			return lines[i].PV[0]
		}
	}
	return lines[0].PV[0]
}

// Levels go from easiest to hardest. Casual is fitted to 66 reviewed games: in
// the positions their ~500 rated players faced, it loses three pawns or more
// about as often (8% of moves against 9%), finds a near-best move about as
// often (49 to 53% against 49%) and gives up 86 to 99 centipawns a move against
// 100. The rest are spaced around it.
var Levels = []Level{
	{Name: "Gentle", About: "Makes a lot of mistakes. Good for trying things out.", Nodes: 4_000, Slack: 70, Lapse: 0.6},
	{Name: "Casual", About: "Slips about as often as a 500 rated player.", Nodes: 8_000, Slack: 20, Lapse: 0.3},
	{Name: "Steady", About: "Slips a little less often.", Nodes: 8_000, Slack: 20, Lapse: 0.2},
	{Name: "Sharp", About: "Still slips, but not often.", Nodes: 10_000, Slack: 18, Lapse: 0.15},
	{Name: "Tough", About: "Rarely slips, and punishes most mistakes.", Nodes: 20_000, Slack: 15, Lapse: 0.07},
	{Name: "Full strength", About: "Stockfish without the brakes. You will lose.", Nodes: 500_000},
}

// Lines is how many of the legal moves have to be rated.
func (l Level) Lines() int {
	if l.Slack == 0 {
		return 1
	}
	return 218 // the most there can be
}
