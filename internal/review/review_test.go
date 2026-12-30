package review

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/openings"
)

func position(t *testing.T, fen string) *chess.Position {
	t.Helper()
	opt, err := chess.FEN(fen)
	if err != nil {
		t.Fatal(err)
	}
	return chess.NewGame(opt).Position()
}

func TestExchange(t *testing.T) {
	for _, c := range []struct {
		name, fen string
		sq        chess.Square
		want      int
	}{
		{"hanging knight", "4k3/8/8/3n4/8/8/8/3RK3 w - - 0 1", chess.D5, 3},
		{"defended knight, rook takes", "4k3/8/4p3/3n4/8/8/8/3RK3 w - - 0 1", chess.D5, 0},
		{"defended knight, pawn takes", "4k3/8/4p3/3n4/4P3/8/8/4K3 w - - 0 1", chess.D5, 2},
		{"defender is pinned", "4k3/8/4n3/3p4/8/8/4R3/3RK3 w - - 0 1", chess.D5, 1},
	} {
		if got := exchange(position(t, c.fen), c.sq); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestScores(t *testing.T) {
	if w := winChance(engine.Score{}); w != 0.5 {
		t.Errorf("level position: %v", w)
	}
	mated := 0
	if w := winChance(engine.Score{Mate: &mated}); w != 0 {
		t.Errorf("checkmated: %v", w)
	}
	if a := moveAccuracy(0.6, 0.6); a != 100 {
		t.Errorf("perfect move: %v", a)
	}
	white, black := gameAccuracy([]float64{.5, .5, .9, .9, .95, .95, 1}, true)
	if white < 99 || black > 75 {
		t.Errorf("white %v black %v", white, black)
	}
}

func TestOpenings(t *testing.T) {
	// Reached by transposition from the usual 1. d4 Nf6 2. c4 g6 order.
	g, err := Parse("1. c4 Nf6 2. d4 g6 3. Nc3 Bg7 *")
	if err != nil {
		t.Fatal(err)
	}
	o, inBook := openings.Lookup(g.Positions[5])
	if !inBook || o == nil || o.ECO != "E61" {
		t.Fatalf("got %+v, %v", o, inBook)
	}
}

func TestClocks(t *testing.T) {
	g, err := Parse(`[TimeControl "180+2"]

1. e4 {[%clk 0:03:00]} 1... e5 {[%clk 0:02:58.5]} 2. Nf3 {[%clk 0:02:55.4]} *`)
	if err != nil {
		t.Fatal(err)
	}
	if s := g.spent(2); s == nil || math.Abs(*s-6.6) > 1e-9 {
		t.Fatalf("spent: %v", s)
	}
}

// Reviews two famous finishes with the real engine.
func TestRun(t *testing.T) {
	home, _ := os.UserHomeDir()
	path := filepath.Join(home, ".local/share/chess-review/stockfish")
	if _, err := exec.LookPath(path); err != nil {
		t.Skip("no engine; run make engine")
	}
	e, err := engine.Start(path, 32)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	run := func(pgn string) *Review {
		t.Helper()
		g, err := Parse(pgn)
		if err != nil {
			t.Fatal(err)
		}
		r, err := g.Run(context.Background(), []*engine.Engine{e}, 60_000, func(int, int) {})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range r.Moves {
			t.Logf("%d %s %-7s %-10s %.2f %s", m.Number, m.Color, m.SAN, m.Class, m.Loss, m.Note)
		}
		return r
	}

	r := run("1. e4 e5 2. Qh5 Nc6 3. Bc4 Nf6 4. Qxf7# 1-0")
	if m := r.Moves[5]; m.Class != Blunder || m.Note != "Allows mate in 1." || m.Cause != AllowsMate {
		t.Errorf("3...Nf6: %+v", m)
	}
	if last := r.Positions[7]; last.Win != 1 {
		t.Errorf("mate should be won for White: %+v", last)
	}

	// The Opera Game.
	r = run("1. e4 e5 2. Nf3 d6 3. d4 Bg4 4. dxe5 Bxf3 5. Qxf3 dxe5 6. Bc4 Nf6 7. Qb3 Qe7 8. Nc3 c6 9. Bg5 b5 10. Nxb5 cxb5 11. Bxb5+ Nbd7 12. O-O-O Rd8 13. Rxd7 Rxd7 14. Rd1 Qe6 15. Bxd7+ Nxd7 16. Qb8+ Nxb8 17. Rd8# 1-0")
	if m := r.Moves[30]; m.SAN != "Qb8+" || m.Class != Brilliant {
		t.Errorf("16. Qb8+: %+v", m)
	}
	if m := r.Moves[31]; m.Class != Forced {
		t.Errorf("16...Nxb8: %+v", m)
	}
	if r.White.Accuracy < r.Black.Accuracy {
		t.Errorf("White %v, Black %v", r.White.Accuracy, r.Black.Accuracy)
	}
}
