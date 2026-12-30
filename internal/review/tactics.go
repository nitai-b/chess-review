package review

import (
	"strings"

	"github.com/corentings/chess/v2"
)

// walk is an engine line replayed on the board. pos[0] is where it starts and
// pos[i+1] is the position after moves[i].
type walk struct {
	pos   []*chess.Position
	moves []*chess.Move
}

func follow(p *chess.Position, san []string) walk {
	w := walk{pos: []*chess.Position{p}}
	for _, s := range san {
		m, err := chess.AlgebraicNotation{}.Decode(p, s)
		if err != nil {
			break
		}
		p = p.Update(m)
		w.pos, w.moves = append(w.pos, p), append(w.moves, m)
	}
	return w
}

// settled is the material balance for c at the last quiet point within eight
// plies: c has just moved and the line's next move is not a capture.
func (w walk) settled(c chess.Color) int {
	first := 0 // plies played, modulo 2, when c has just moved
	if w.pos[0].Turn() == c {
		first = 1
	}
	out := balance(w.pos[0], c)
	for n := 1; n < len(w.moves) && n <= 8; n++ {
		if n%2 == first && !captures(w.pos[n], w.moves[n]) {
			out = balance(w.pos[n], c)
		}
	}
	return out
}

func captures(p *chess.Position, m *chess.Move) bool {
	return p.Board().Piece(m.S2()) != chess.NoPiece || m.HasTag(chess.EnPassant)
}

type motif string

const (
	takes    motif = "takes" // simply captures something
	promotes motif = "promotes"
	forks    motif = "forks"
	pins     motif = "pins"
	skewers  motif = "skewers"
	uncovers motif = "uncovers" // discovered attack
	traps    motif = "traps"    // attacks a piece that cannot be saved
)

// tactic is the idea behind the first move of a line.
type tactic struct {
	kind    motif
	targets []chess.Square // on the board after the move, or before it for takes
	by      chess.Square   // the attacking piece, for uncovers
}

// find names the tactic in a line that is already known to win material. A
// tactic only counts if the line goes on to collect one of its targets. won is
// the material the line wins.
func (w walk) find(won int) *tactic {
	if len(w.moves) == 0 {
		return nil
	}
	m, before := w.moves[0], w.pos[0]
	to := m.S2()
	if m.Promo() != chess.NoPieceType {
		return &tactic{kind: promotes}
	}
	if captures(before, m) && exchange(before, to) > 0 {
		capture := &tactic{kind: takes, targets: []chess.Square{to}}
		// Winning more than what it takes means there is a second point to it.
		if won > value(before.Board().Piece(to).Type()) {
			if t := w.threat(); t != nil && t.kind == forks {
				return t
			}
		}
		return capture
	}
	return w.threat()
}

// threat finds what a line's first move attacks and later collects.
func (w walk) threat() *tactic {
	m, before, after := w.moves[0], w.pos[0], w.pos[1]
	me, to := before.Turn(), m.S2()

	// What the same side captures on its next two moves, and with what.
	taken := map[chess.Square]chess.Square{}
	for i := 2; i < len(w.moves) && i <= 4; i += 2 {
		if captures(w.pos[i], w.moves[i]) {
			if _, ok := taken[w.moves[i].S2()]; !ok {
				taken[w.moves[i].S2()] = w.moves[i].S1()
			}
		}
	}
	if len(taken) == 0 {
		return nil
	}
	board := after.Board()
	mover := board.Piece(to)
	enemy := func(sq chess.Square) bool {
		p := board.Piece(sq)
		return p != chess.NoPiece && p.Color() != me
	}
	worth := func(sq chess.Square) int {
		if t := board.Piece(sq).Type(); t != chess.King {
			return value(t)
		}
		return 100
	}

	var hit []chess.Square
	collected := false
	for _, sq := range board.AttacksFrom(to) {
		if !enemy(sq) {
			continue
		}
		if worth(sq) > value(mover.Type()) || worth(sq) >= 3 && !defended(after, sq) {
			hit = append(hit, sq)
			collected = collected || taken[sq] == to && has(taken, sq)
		}
	}
	if len(hit) >= 2 && collected {
		return &tactic{kind: forks, targets: hit}
	}

	for _, line := range rays(board, to) {
		front, back := line[0], line[1]
		if !enemy(front) || !enemy(back) || worth(back) < 3 {
			continue
		}
		// Nothing is tied down if capturing the piece behind would lose material.
		if worth(back) <= value(mover.Type()) && defended(after, back) {
			continue
		}
		if worth(back) > worth(front) && has(taken, front) {
			return &tactic{kind: pins, targets: []chess.Square{front, back}}
		}
		if worth(front) > worth(back) && has(taken, back) && taken[back] == to {
			return &tactic{kind: skewers, targets: []chess.Square{front, back}}
		}
	}

	for sq, from := range taken {
		if from == to || !enemy(sq) || worth(sq) < 3 || board.Piece(from).Color() != me {
			continue
		}
		if attacks(after, from, sq) && !attacks(before, from, sq) {
			return &tactic{kind: uncovers, targets: []chess.Square{sq}, by: from}
		}
	}
	if len(hit) == 1 && collected && worth(hit[0]) < 100 {
		return &tactic{kind: traps, targets: hit}
	}
	return nil
}

func has(m map[chess.Square]chess.Square, sq chess.Square) bool { _, ok := m[sq]; return ok }

func attacks(p *chess.Position, from, to chess.Square) bool {
	for _, sq := range p.Board().AttacksFrom(from) {
		if sq == to {
			return true
		}
	}
	return false
}

// defended reports whether a piece has another of its own side guarding it.
func defended(p *chess.Position, sq chess.Square) bool {
	c := p.Board().Piece(sq).Color()
	for from, piece := range p.Board().SquareMap() {
		if from != sq && piece.Color() == c && attacks(p, from, sq) {
			return true
		}
	}
	return false
}

// rays returns, for each direction a sliding piece attacks, the first two
// occupied squares.
func rays(b *chess.Board, from chess.Square) [][2]chess.Square {
	t := b.Piece(from).Type()
	var out [][2]chess.Square
	for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
		straight := d[0] == 0 || d[1] == 0
		if t != chess.Queen && !(t == chess.Rook && straight) && !(t == chess.Bishop && !straight) {
			continue
		}
		var found []chess.Square
		f, r := int(from.File())+d[0], int(from.Rank())+d[1]
		for f >= 0 && f < 8 && r >= 0 && r < 8 && len(found) < 2 {
			if sq := chess.NewSquare(chess.File(f), chess.Rank(r)); b.Piece(sq) != chess.NoPiece {
				found = append(found, sq)
			}
			f, r = f+d[0], r+d[1]
		}
		if len(found) == 2 {
			out = append(out, [2]chess.Square{found[0], found[1]})
		}
	}
	return out
}

// threatened is what the opponent could win on sq if the side to move passed.
func threatened(p *chess.Position, sq chess.Square) int {
	f := strings.Fields(p.String())
	f[1], f[3] = map[string]string{"w": "b", "b": "w"}[f[1]], "-"
	q := parseFEN(strings.Join(f, " "))
	if q == nil {
		return 0
	}
	return exchange(q, sq)
}

func parseFEN(fen string) *chess.Position {
	opt, err := chess.FEN(fen)
	if err != nil {
		return nil
	}
	return chess.NewGame(opt).Position()
}

// backRank reports whether a mated king is stuck behind its own pieces on its
// first rank, with the check coming along that rank.
func backRank(p *chess.Position) bool {
	loser := p.Turn()
	home, step := chess.Rank1, 1
	if loser == chess.Black {
		home, step = chess.Rank8, -1
	}
	b := p.Board()
	var king chess.Square = chess.NoSquare
	for sq, piece := range b.SquareMap() {
		if piece.Type() == chess.King && piece.Color() == loser {
			king = sq
		}
	}
	if king == chess.NoSquare || king.Rank() != home {
		return false
	}
	for f := max(0, int(king.File())-1); f <= min(7, int(king.File())+1); f++ {
		if b.Piece(chess.NewSquare(chess.File(f), chess.Rank(int(home)+step))).Color() != loser {
			return false
		}
	}
	for sq, piece := range b.SquareMap() {
		if piece.Color() != loser && sq.Rank() == home && attacks(p, sq, king) {
			return true
		}
	}
	return false
}
