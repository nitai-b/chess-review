package play

import (
	"math"
	"strings"
	"testing"

	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/review"
)

func TestEnd(t *testing.T) {
	for _, c := range []struct{ name, moves, outcome, reason string }{
		{"going on", "e2e4", "", ""},
		{"mate", "f2f3 e7e5 g2g4 d8h4", "0-1", "checkmated"},
		{"twice", "g1f3 g8f6 f3g1 f6g8", "", ""},
		{"three times", "g1f3 g8f6 f3g1 f6g8 g1f3 g8f6 f3g1 f6g8", "1/2-1/2", "repetition"},
		{"stalemate", "e2e3 a7a5 d1h5 a8a6 h5a5 h7h5 h2h4 a6h6 a5c7 f7f6 c7d7 e8f7 d7b7 d8d3 b7b8 d3h7 b8c8 f7g6 c8e6", "1/2-1/2", "stalemate"},
	} {
		m := Match{Moves: strings.Fields(c.moves)}
		g, err := m.Replay()
		if err != nil {
			t.Fatal(c.name, err)
		}
		if o, r := End(g); o != c.outcome || r != c.reason {
			t.Errorf("%s: %q %q", c.name, o, r)
		}
	}
	if _, err := (&Match{Moves: []string{"e2e5"}}).Replay(); err == nil {
		t.Error("accepted an illegal move")
	}
}

func TestPGN(t *testing.T) {
	m := Match{Moves: strings.Fields("f2f3 e7e5 g2g4 d8h4"), Outcome: "0-1"}
	pgn, err := m.PGN("me", "Stockfish (Casual)")
	if err != nil {
		t.Fatal(err)
	}
	g, err := review.Parse(pgn)
	if err != nil || strings.Join(g.SAN, " ") != "f3 e5 g4 Qh4#" {
		t.Errorf("%v from %s", err, pgn)
	}
}

func TestTally(t *testing.T) {
	m := Match{White: true, Moves: strings.Fields("e2e4 e7e5 g1f3 b8c6 f1c4"), Tries: []Try{
		{Ply: 1, UCI: "f2f3", Warned: true}, {Ply: 1, UCI: "g2g4", Warned: true}, // both taken back
		{Ply: 3, UCI: "g1f3", Warned: true}, // played anyway
		{Ply: 7, UCI: "a2a3"},               // resigned instead
	}}
	if got := m.Tally(); got != (Tally{Moves: 3, Blunders: 2, Fixed: 1}) {
		t.Errorf("%+v", got)
	}
	if m.Warned() != 3 || m.Turn() {
		t.Errorf("warned %d, turn %v", m.Warned(), m.Turn())
	}
}

func TestLevels(t *testing.T) {
	mate, mated := 2, -1
	lines := []engine.Line{
		{Score: engine.Score{Mate: &mate}, PV: []string{"a"}}, {Score: engine.Score{CP: 900}, PV: []string{"b"}},
		{Score: engine.Score{CP: 850}, PV: []string{"c"}}, {Score: engine.Score{Mate: &mated}, PV: []string{"d"}},
	}
	for _, l := range Levels {
		sum, before := 0.0, 2.0
		for _, c := range l.chances(lines) {
			if c > before {
				t.Errorf("%s: a worse move is likelier", l.Name)
			}
			sum, before = sum+c, c
		}
		if math.Abs(sum-1) > 1e-9 {
			t.Errorf("%s: chances add up to %v", l.Name, sum)
		}
	}
	if best := Levels[len(Levels)-1]; best.Pick(lines) != "a" || best.Lines() != 1 {
		t.Error("full strength must play the best move")
	}
}
