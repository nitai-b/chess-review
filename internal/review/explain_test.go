package review

import (
	"strings"
	"testing"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/engine"
)

func TestExplainSlip(t *testing.T) {
	line := func(cp int, san string) *Line { return &Line{Score: engine.Score{CP: cp}, SAN: strings.Fields(san)} }
	mate := func(n int, san string) *Line { return &Line{Score: engine.Score{Mate: &n}, SAN: strings.Fields(san)} }
	for _, c := range []struct {
		name, fen, move string
		best, reply     *Line
		cause           Cause
		note, better    string
	}{
		{"piece put where it can be taken", "r1bqk1nr/pppp1ppp/2n5/2b1p3/2B1P3/5N2/PPPP1PPP/RNBQK2R w KQkq - 4 4", "f3g5",
			line(20, "Nc3 Nf6 d3 a6"), line(-400, "Qxg5 O-O Qh4 Nc3 Nf6"), Hangs, "Puts the knight on g5, where nothing defends it.", "After Nc3, White is about level."},
		{"threat ignored", "rnbqk2r/ppp2ppp/8/3nP3/1b6/2P5/PP2BPPP/RNBQK1NR b KQkq - 0 6", "e8g8",
			line(100, "Be7 Nf3 Nc6 Qb3"), line(400, "cxb4 Nc6 Nf3 Be6"), Hangs, "Ignores the threat to the bishop on b4.", "Be7 saves the bishop on b4, and Black is slightly worse."},
		{"defender moves away", "rn2k3/pp1b3p/4pp1n/1pR3B1/3PqNp1/2P5/PP3PPP/R2Q2K1 w q - 2 19", "c5c7",
			line(500, "Bxh6 Nc6 d5"), line(-300, "fxg5 Nd3 Na6"), Hangs, "Stops defending the bishop on g5.", "Bxh6 takes the undefended knight on h6."},
		{"fork allowed", "5k2/pp5R/2b1p3/1p3n2/2nP1p2/2P2P2/PP1q2KP/4RQ2 w - - 7 33", "e1e2",
			line(0, "Kh3 Nce3 Qg1"), line(-600, "Nce3+ Kh3 Nxf1 Rxd2 Nxd2 Kg4 Kg8 Rh3"), AllowsTactic, "Allows Nce3+, which forks", "After Kh3, White is about level."},
		{"fork missed", "rnb1k1nr/pp2q1b1/2p1p2p/1B1pN3/3P2p1/2N5/PPP2PPP/R1BQ1RK1 w kq - 0 11", "b5a4",
			line(700, "Ng6 Qf7 Nxh8 Bxh8 Be2 h5 f3"), line(60, "Bxe5 dxe5 a5"), MissesTactic, "Misses Ng6, which forks the queen on e7 and the rook on h8.", "Ng6 forks"},
		{"mate allowed", "rq3r1k/p3Np1p/1b4p1/1n2p3/6P1/3b1Q1P/1B1N1P2/R3R1K1 b - - 3 25", "f8d8",
			line(150, "f6 Qxd3"), mate(1, "Qf6#"), AllowsMate, "Allows Qf6#.", ""},
		{"back rank mate missed", "6k1/5ppp/8/8/8/8/5PPP/R5K1 w - - 0 1", "a1a7",
			mate(1, "Ra8#"), line(500, "Kf8"), MissesMate, "Misses mate in 1 with Ra8#.", "Ra8# is checkmate."},
	} {
		e, err := ExplainSlip(chess.NoColor, position(t, c.fen), c.move, c.best, c.reply)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if e.Cause != c.cause || !strings.HasPrefix(e.Note, c.note) || !strings.HasPrefix(e.Better.Text, c.better) {
			t.Errorf("%s: %s, %q, better %q", c.name, e.Cause, e.Note, e.Better.Text)
		}
	}
}

func TestPins(t *testing.T) {
	p := position(t, "4k3/8/8/4n3/8/8/8/R3K3 w - - 0 1")
	w := follow(p, strings.Fields("Ra5 Kd8 Rxe5"))
	if got := w.find(3); got == nil || got.kind != traps {
		t.Errorf("Ra5 only attacks the knight: %+v", got)
	}
	w = follow(position(t, "4k3/8/8/4n3/8/8/8/R6K w - - 0 1"), strings.Fields("Re1 Kd7 Rxe5"))
	if got := w.find(3); got == nil || got.kind != pins {
		t.Errorf("Re1 pins the knight to the king: %+v", got)
	}
}

func TestBackRank(t *testing.T) {
	if !backRank(position(t, "R5k1/5ppp/8/8/8/8/5PPP/6K1 b - - 0 1")) {
		t.Error("should be a back-rank mate")
	}
	if backRank(position(t, "R5k1/5pp1/7p/8/8/8/8/6RK b - - 0 1")) {
		t.Error("the king has h7")
	}
}

func TestVoice(t *testing.T) {
	p := position(t, "rnbqkbnr/ppp2p2/4p2p/3pP1p1/3P4/3B1N2/PPP2PPP/RNBQK2R b KQkq - 1 5")
	best := &Line{Score: engine.Score{CP: 110}, SAN: strings.Fields("c5 c3 Nc6 h3")}
	reply := &Line{Score: engine.Score{CP: 420}, SAN: strings.Fields("Bg6+ Ke7 h4 Bg7")}
	for you, want := range map[chess.Color][2]string{
		chess.NoColor: {"Black goes from", "After c5, Black is"},
		chess.Black:   {"You go from", "After c5, you are"},
		chess.White:   {"Your opponent goes from", "After c5, your opponent is"},
	} {
		e, err := ExplainSlip(you, p, "f7f6", best, reply)
		if err != nil || !strings.HasPrefix(e.Note, want[0]) || !strings.HasPrefix(e.Better.Text, want[1]) {
			t.Errorf("%v: %q %q %v", you, e.Note, e.Better.Text, err)
		}
	}
}
