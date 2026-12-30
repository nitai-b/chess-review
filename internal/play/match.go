package play

import (
	"fmt"
	"strings"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/review"
)

// Unlimited is the value of Match.Warnings for a warning at every blunder.
const Unlimited = -1

// Match is a game against the computer.
type Match struct {
	ID        int64
	StartedAt time.Time
	White     bool // the player's side
	Level     int  // index in Levels
	Warnings  int  // how many blunders to warn about, or Unlimited
	Moves     []string
	Tries     []Try
	Outcome   string // empty while it is being played
	Reason    string // in chess.com's words, like the imported games
	GameID    int64  // where it is kept once it is over
}

// Try is a blunder the player went for, whether or not it was taken back.
type Try struct {
	Ply    int // position it would lead to
	UCI    string
	SAN    string
	FEN    string // position it leads to
	Loss   float64
	Cause  review.Cause
	Reply  review.Line // how it is punished
	Warned bool
}

// Replay sets up the position after the match's moves.
func (m *Match) Replay() (*chess.Game, error) {
	g := chess.NewGame()
	for _, uci := range m.Moves {
		if err := Push(g, uci); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// Push plays a move if it is legal.
func Push(g *chess.Game, uci string) error {
	for _, m := range g.ValidMoves() {
		if m.String() == uci {
			return g.PushNotationMove(uci, chess.UCINotation{}, nil)
		}
	}
	return fmt.Errorf("%q is not legal here", uci)
}

// End tells whether the rules end the game here. Draws that a player would
// have to claim count too, as they do on chess.com.
func End(g *chess.Game) (outcome, reason string) {
	p := g.Position()
	switch p.Status() {
	case chess.Checkmate:
		if p.Turn() == chess.White {
			return "0-1", "checkmated"
		}
		return "1-0", "checkmated"
	case chess.Stalemate:
		return "1/2-1/2", "stalemate"
	}
	if g.Method() == chess.InsufficientMaterial {
		return "1/2-1/2", "insufficient"
	}
	seen := 0
	for _, q := range g.Positions() {
		if place(q) == place(p) {
			seen++
		}
	}
	switch {
	case seen >= 3:
		return "1/2-1/2", "repetition"
	case p.HalfMoveClock() >= 100:
		return "1/2-1/2", "50move"
	}
	return "", ""
}

// place is what has to be the same for a position to be repeated.
func place(p *chess.Position) string {
	return strings.Join(strings.Fields(p.String())[:3], " ")
}

// Turn reports whether the player is to move.
func (m *Match) Turn() bool { return (len(m.Moves)%2 == 0) == m.White }

// Warned counts the warnings given so far.
func (m *Match) Warned() (n int) {
	for _, t := range m.Tries {
		if t.Warned {
			n++
		}
	}
	return n
}

// Tally sums up the player's side of a match.
type Tally struct {
	Moves    int `json:"moves"`
	Blunders int `json:"blunders"` // moves where the first idea, or a later one, was a blunder
	Fixed    int `json:"fixed"`    // of those, how many were taken back for something better
}

func (m *Match) Tally() Tally {
	t := Tally{Moves: len(m.Moves) / 2}
	if m.White {
		t.Moves = (len(m.Moves) + 1) / 2
	}
	kept := map[int]bool{} // by ply: was the blunder played after all?
	for _, try := range m.Tries {
		if try.Ply <= len(m.Moves) { // else nothing has been played there yet
			kept[try.Ply] = kept[try.Ply] || m.Moves[try.Ply-1] == try.UCI
		}
	}
	t.Blunders = len(kept)
	for _, k := range kept {
		if !k {
			t.Fixed++
		}
	}
	return t
}

// PGN writes a finished match down.
func (m *Match) PGN(white, black string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "[Event \"Game against the computer\"]\n[Date \"%s\"]\n[White \"%s\"]\n[Black \"%s\"]\n[Result \"%s\"]\n\n",
		m.StartedAt.Format("2006.01.02"), white, black, m.Outcome)
	g := chess.NewGame()
	for i, uci := range m.Moves {
		if i%2 == 0 {
			fmt.Fprintf(&b, "%d. ", i/2+1)
		}
		before := g.Position()
		mv, err := chess.UCINotation{}.Decode(before, uci)
		if err != nil {
			return "", err
		}
		b.WriteString(chess.AlgebraicNotation{}.Encode(before, mv) + " ")
		if err := Push(g, uci); err != nil {
			return "", err
		}
	}
	return b.String() + m.Outcome, nil
}
