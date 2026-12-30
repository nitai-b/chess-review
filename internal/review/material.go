package review

import "github.com/corentings/chess/v2"

func value(t chess.PieceType) int {
	switch t {
	case chess.Pawn:
		return 1
	case chess.Knight, chess.Bishop:
		return 3
	case chess.Rook:
		return 5
	case chess.Queen:
		return 9
	}
	return 0
}

// balance is the material count from one side's point of view.
func balance(p *chess.Position, c chess.Color) int {
	total := 0
	for _, piece := range p.Board().SquareMap() {
		if piece.Color() == c {
			total += value(piece.Type())
		} else {
			total -= value(piece.Type())
		}
	}
	return total
}

// exchange is the material the side to move wins by capturing on sq, with both
// sides recapturing with their cheapest piece and free to stop. It uses legal
// moves, so pins and checks count.
func exchange(p *chess.Position, sq chess.Square) int {
	target := value(p.Board().Piece(sq).Type())
	if target == 0 {
		return 0
	}
	var cheapest *chess.Move
	cost := 0
	for _, m := range p.ValidMoves() {
		if m.S2() != sq {
			continue
		}
		v := value(p.Board().Piece(m.S1()).Type())
		if v == 0 {
			v = 100 // the king captures last
		}
		if cheapest == nil || v < cost {
			cheapest, cost = &m, v
		}
	}
	if cheapest == nil {
		return 0
	}
	return max(0, target-exchange(p.Update(cheapest), sq))
}

// sacrificed is how much material a move offers: the most the opponent can now
// win from one of the mover's pieces, less what the move itself captured.
func sacrificed(before, after *chess.Position, m *chess.Move) int {
	most := 0
	for sq, piece := range after.Board().SquareMap() {
		if piece.Color() == before.Turn() && value(piece.Type()) >= 3 {
			most = max(most, exchange(after, sq))
		}
	}
	return most - value(before.Board().Piece(m.S2()).Type())
}
