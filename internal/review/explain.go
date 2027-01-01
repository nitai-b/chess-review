package review

import (
	"fmt"
	"strings"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/engine"
)

// Cause groups slips by what went wrong.
type Cause string

const (
	AllowsMate     Cause = "allows-mate"
	MissesMate     Cause = "misses-mate"
	Hangs          Cause = "hangs-piece"
	AllowsTactic   Cause = "allows-tactic"
	LosesMaterial  Cause = "loses-material"
	MissesTactic   Cause = "misses-tactic"
	MissesMaterial Cause = "misses-material"
	Positional     Cause = "positional"
)

// Idea is a line worth seeing, with what it shows.
type Idea struct {
	Text string   `json:"text"`
	FEN  string   `json:"fen"` // where the line starts
	SAN  []string `json:"san"`
	UCI  string   `json:"uci"` // first move
}

// Explanation says what a move did.
type Explanation struct {
	Note   string `json:"note"`
	Cause  Cause  `json:"cause,omitempty"`  // only for slips
	Threat *Idea  `json:"threat,omitempty"` // how the opponent punishes it
	Better *Idea  `json:"better,omitempty"` // what to play instead
}

// Slip reports whether the class is worse than good.
func (c Class) Slip() bool {
	return c == Inaccuracy || c == Mistake || c == Miss || c == Blunder
}

// Explain fills in the explanation of the wanted moves, or of all if want is
// nil. The side given as you is addressed as such; NoColor names both sides.
// It needs no engine, so stored reviews benefit when it gets better.
func (r *Review) Explain(you chess.Color, want func(Move) bool) {
	for i := range r.Moves {
		m := &r.Moves[i]
		if i+1 >= len(r.Positions) {
			return
		}
		if want != nil && !want(*m) {
			continue
		}
		before := parseFEN(r.Positions[i].FEN)
		if before == nil {
			continue
		}
		best, reply := first(r.Positions[i].Lines), first(r.Positions[i+1].Lines)
		if m.Class.Slip() {
			if e, err := ExplainSlip(you, before, m.UCI, best, reply); err == nil {
				m.Explanation = e
			}
			continue
		}
		m.Explanation = Explanation{Note: praise(before, m, best)}
		if m.Class == Book && r.Opening != nil {
			m.Note = r.Opening.Name + "."
		}
		if m.Class == Good && best != nil {
			m.Better = Improvement(you, before, *best)
		}
	}
}

func first(l []Line) *Line {
	if len(l) == 0 {
		return nil
	}
	return &l[0]
}

// Loss is the win chance the side to move gives up by going from its best line
// to a position where the opponent has reply.
func Loss(before *chess.Position, best, reply Line) float64 {
	return max(0, chance(best.Score, before.Turn())-chance(reply.Score, before.Turn()))
}

func praise(before *chess.Position, m *Move, best *Line) string {
	base := map[Class]string{
		Book:      "A known opening move.",
		Forced:    "The only legal move.",
		Brilliant: "Gives up material, and it works.",
		Great:     "The only good move here.",
		Best:      "The engine's first choice.",
		Excellent: "As good as the best move, or very close.",
		Good:      "Fine, though there was something slightly better.",
	}[m.Class]
	if strings.HasSuffix(m.SAN, "#") {
		return "Checkmate."
	}
	if best == nil || best.UCI != m.UCI || m.Class == Book || m.Class == Forced {
		return base
	}
	if n := mateIn(best.Score, before.Turn()); n > 0 {
		return fmt.Sprintf("%s It leads to mate in %d.", base, n)
	}
	w := follow(before, best.SAN)
	if w.settled(before.Turn()) > balance(before, before.Turn()) {
		if t := w.find(w.settled(before.Turn()) - balance(before, before.Turn())); t != nil {
			return base + " It " + describe(w, t) + "."
		}
	}
	return base
}

// ExplainSlip explains a bad move, given the best line in the position before
// it and the opponent's best line after it. Either may be nil.
func ExplainSlip(you chess.Color, before *chess.Position, uci string, best, reply *Line) (Explanation, error) {
	m, err := chess.UCINotation{}.Decode(before, uci)
	if err != nil {
		return Explanation{}, err
	}
	me := before.Turn()
	after := before.Update(m)
	e := Explanation{Note: "Gives the opponent an easier game.", Cause: Positional}
	start := balance(before, me)

	ideal, bestMate := start, 0
	var good walk
	if best != nil {
		good = follow(before, best.SAN)
		ideal, bestMate = good.settled(me), mateIn(best.Score, me)
	}
	if best != nil {
		e.Better = Improvement(you, before, *best)
	}

	if reply != nil && len(reply.SAN) > 0 {
		bad := follow(after, reply.SAN)
		answer := reply.SAN[0]
		e.Threat = &Idea{FEN: after.String(), SAN: reply.SAN, UCI: reply.UCI}
		// Material that was lost anyway is not this move's fault.
		lost := min(start, ideal) - bad.settled(me)
		if n := mateIn(reply.Score, me.Other()); n > 0 {
			e.Cause = AllowsMate
			e.Note = fmt.Sprintf("Allows mate in %d, starting with %s.", n, answer)
			if n == 1 {
				e.Note = fmt.Sprintf("Allows %s.", answer)
			}
			e.Threat.Text = fmt.Sprintf("%s forces mate in %d.", answer, n)
			if n == 1 {
				e.Threat.Text = answer + " is checkmate."
			}
			if last := bad.pos[len(bad.pos)-1]; last.Status() == chess.Checkmate && backRank(last) {
				e.Threat.Text += " The king is stuck on its back rank behind its own pieces."
			}
			return e, nil
		}
		if bestMate == 0 && lost > 0 {
			explainLoss(&e, you, before, m, bad, answer, lost)
			return e, nil
		}
	}

	switch won := ideal - start; {
	case bestMate > 0:
		e.Cause = MissesMate
		e.Note = fmt.Sprintf("Misses mate in %d with %s.", bestMate, best.SAN[0])
	case won > 0:
		e.Cause = MissesMaterial
		e.Note = fmt.Sprintf("Misses %s, which wins %s.", best.SAN[0], points(won))
		if t := good.find(won); t != nil {
			if t.kind != takes && t.kind != promotes {
				e.Cause = MissesTactic
			}
			e.Note = fmt.Sprintf("Misses %s, which %s.", best.SAN[0], describe(good, t))
		}
	default:
		if uncastles(before, after, m) {
			e.Note = "Moves the king and gives up castling."
		} else if best != nil && reply != nil {
			was, now := standing(chance(best.Score, me)), standing(chance(reply.Score, me))
			if was != now {
				e.Note = fmt.Sprintf("%s from %s to %s.", goes(me, you), was, now)
			} else {
				e.Note = fmt.Sprintf("Cuts %s winning chances from %.0f%% to %.0f%%.", whose(me, you), 100*chance(best.Score, me), 100*chance(reply.Score, me))
			}
		}
	}
	if e.Threat != nil {
		e.Threat.Text = fmt.Sprintf("After %s, %s %s.", reply.SAN[0], is(me, you), standing(chance(reply.Score, me)))
	}
	return e, nil
}

// explainLoss covers a slip whose punishment wins material.
func explainLoss(e *Explanation, you chess.Color, before *chess.Position, m *chess.Move, bad walk, answer string, lost int) {
	after := bad.pos[0]
	t := bad.find(lost)
	if t == nil {
		e.Cause = LosesMaterial
		e.Note = fmt.Sprintf("Loses %s after %s.", points(lost), answer)
		e.Threat.Text = fmt.Sprintf("The line starting with %s wins %s.", answer, points(lost))
		return
	}
	if t.kind != takes {
		e.Cause = AllowsTactic
		what := describe(bad, t)
		e.Note = fmt.Sprintf("Allows %s, which %s.", answer, what)
		e.Threat.Text = fmt.Sprintf("%s %s. All told, that wins %s.", answer, what, points(lost))
		return
	}

	sq := t.targets[0]
	piece := after.Board().Piece(sq)
	thing := name(piece) + " on " + sq.String()
	e.Cause = Hangs
	if value(piece.Type()) < 3 {
		e.Cause = LosesMaterial
	}
	how := "nothing defends it"
	if defended(after, sq) {
		how = "it is not defended well enough"
		if attacker := after.Board().Piece(bad.moves[0].S1()); value(attacker.Type()) > 0 && value(attacker.Type()) < value(piece.Type()) {
			how = "it can be taken by a " + name(attacker)
		}
	}
	switch from := m.S1(); {
	case sq == m.S2() && captures(before, m):
		e.Note = fmt.Sprintf("Takes on %s, but loses the %s: %s.", sq, name(piece), how)
	case sq == m.S2():
		e.Note = fmt.Sprintf("Puts the %s, where %s.", thing, how)
	case attacks(before, from, sq) && !attacks(after, m.S2(), sq):
		e.Note = fmt.Sprintf("Stops defending the %s.", thing)
	case threatened(before, sq) > 0:
		e.Note = fmt.Sprintf("Ignores the threat to the %s.", thing)
	default:
		e.Note = fmt.Sprintf("Leaves the %s open to capture.", thing)
	}
	e.Threat.Text = fmt.Sprintf("%s takes the %s for free.", answer, name(piece))
	if lost != value(piece.Type()) {
		e.Threat.Text = fmt.Sprintf("%s takes the %s. All told, the line costs %s %s.", answer, name(piece), whom(before.Turn(), you), points(lost))
	}
}

// Improvement explains a good line, seen from the side to move.
func Improvement(you chess.Color, before *chess.Position, best Line) *Idea {
	if len(best.SAN) == 0 {
		return nil
	}
	me, move := before.Turn(), best.SAN[0]
	idea := &Idea{FEN: before.String(), SAN: best.SAN, UCI: best.UCI}
	if n := mateIn(best.Score, me); n == 1 {
		idea.Text = move + " is checkmate."
		return idea
	} else if n > 0 {
		idea.Text = fmt.Sprintf("%s forces mate in %d.", move, n)
		return idea
	}
	w := follow(before, best.SAN)
	if won := w.settled(me) - balance(before, me); won > 0 {
		idea.Text = fmt.Sprintf("%s wins %s.", move, points(won))
		if t := w.find(won); t != nil {
			idea.Text = fmt.Sprintf("%s %s.", move, describe(w, t))
		}
		return idea
	}
	stand := standing(chance(best.Score, me))
	idea.Text = fmt.Sprintf("After %s, %s %s.", move, is(me, you), stand)
	if len(w.moves) == 0 {
		return idea
	}
	// Does it rescue something the opponent was about to take?
	saved, most := chess.NoSquare, 1
	for sq, piece := range before.Board().SquareMap() {
		if piece.Color() != me || value(piece.Type()) < 3 {
			continue
		}
		now := sq
		if w.moves[0].S1() == sq {
			now = w.moves[0].S2()
		}
		if threat := threatened(before, sq); threat > most && exchange(w.pos[1], now) == 0 {
			saved, most = sq, threat
		}
	}
	if saved != chess.NoSquare {
		idea.Text = fmt.Sprintf("%s saves the %s on %s, and %s %s.", move, name(before.Board().Piece(saved)), saved, is(me, you), stand)
	}
	return idea
}

// describe finishes a sentence whose subject is the first move of the line.
func describe(w walk, t *tactic) string {
	board := w.pos[1].Board()
	at := func(sq chess.Square) string {
		p := board.Piece(sq)
		if p.Type() == chess.King {
			return "the king"
		}
		return "the " + name(p) + " on " + sq.String()
	}
	switch t.kind {
	case promotes:
		return "promotes a pawn"
	case takes:
		p := w.pos[0].Board().Piece(t.targets[0])
		if defended(w.pos[0], t.targets[0]) {
			return "wins material by taking the " + name(p) + " on " + t.targets[0].String()
		}
		return "takes the undefended " + name(p) + " on " + t.targets[0].String()
	case forks:
		var all []string
		for _, sq := range t.targets {
			all = append(all, at(sq))
		}
		return "forks " + strings.Join(all[:len(all)-1], ", ") + " and " + all[len(all)-1]
	case pins:
		return "pins " + at(t.targets[0]) + " to " + at(t.targets[1])
	case skewers:
		return "attacks " + at(t.targets[0]) + " with " + at(t.targets[1]) + " behind it"
	case uncovers:
		return "uncovers an attack on " + at(t.targets[0]) + " from " + at(t.by)
	}
	return "wins " + at(t.targets[0]) + " by attacking it"
}

func name(p chess.Piece) string {
	switch p.Type() {
	case chess.King:
		return "king"
	case chess.Queen:
		return "queen"
	case chess.Rook:
		return "rook"
	case chess.Bishop:
		return "bishop"
	case chess.Knight:
		return "knight"
	}
	return "pawn"
}

func points(n int) string {
	switch n {
	case 1:
		return "a pawn"
	case 3:
		return "a piece"
	case 5:
		return "a rook's worth of material"
	case 9:
		return "a queen's worth of material"
	}
	return fmt.Sprintf("about %d points of material", n)
}

// These name a side in a sentence, speaking to the player when it is theirs.
func goes(c, you chess.Color) string {
	switch you {
	case chess.NoColor:
		return c.Name() + " goes"
	case c:
		return "You go"
	}
	return "Your opponent goes"
}

func is(c, you chess.Color) string {
	switch you {
	case chess.NoColor:
		return c.Name() + " is"
	case c:
		return "you are"
	}
	return "your opponent is"
}

func whom(c, you chess.Color) string {
	switch you {
	case chess.NoColor:
		return c.Name()
	case c:
		return "you"
	}
	return "your opponent"
}

func whose(c, you chess.Color) string {
	if you == c {
		return "your"
	}
	return whom(c, you) + "'s"
}

// chance is c's win chance from a score kept for White.
func chance(s engine.Score, c chess.Color) float64 {
	if c == chess.Black {
		s = s.Neg()
	}
	return winChance(s)
}

// mateIn is how soon c mates in a score kept for White, or 0.
func mateIn(s engine.Score, c chess.Color) int {
	if s.Mate == nil {
		return 0
	}
	if c == chess.Black {
		return max(0, -*s.Mate)
	}
	return max(0, *s.Mate)
}

func standing(win float64) string {
	switch {
	case win >= 0.9:
		return "winning"
	case win >= 0.7:
		return "clearly better"
	case win >= 0.57:
		return "slightly better"
	case win > 0.43:
		return "about level"
	case win > 0.3:
		return "slightly worse"
	case win > 0.1:
		return "clearly worse"
	}
	return "losing"
}

func uncastles(before, after *chess.Position, m *chess.Move) bool {
	me := before.Turn()
	if before.Board().Piece(m.S1()).Type() != chess.King || m.HasTag(chess.KingSideCastle) || m.HasTag(chess.QueenSideCastle) {
		return false
	}
	can := func(p *chess.Position) bool {
		return p.CastleRights().CanCastle(me, chess.KingSide) || p.CastleRights().CanCastle(me, chess.QueenSide)
	}
	return can(before) && !can(after)
}
