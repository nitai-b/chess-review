package main

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

const (
	blunderLoss  = 0.20    // win chance given up, the same limit as in a review
	blunderNodes = 250_000 // enough to spot one, and quick
	compareWith  = 5       // earlier matches to compare a finished one with
)

// matchView is a match as the page sees it.
type matchView struct {
	ID       int64      `json:"id"`
	Color    string     `json:"color"`
	Level    int        `json:"level"`
	Warnings int        `json:"warnings"`
	Left     int        `json:"left"` // warnings to go, or play.Unlimited
	Moves    []string   `json:"moves"`
	Outcome  string     `json:"outcome"`
	Reason   string     `json:"reason"`
	GameID   int64      `json:"gameId,omitempty"`
	Tally    play.Tally `json:"tally"`
	// Earlier adds up the matches before a finished one.
	Earlier *earlier `json:"earlier,omitempty"`
}

type earlier struct {
	Games int `json:"games"`
	play.Tally
}

func (s *Server) view(ctx context.Context, m *play.Match) (matchView, error) {
	v := matchView{ID: m.ID, Color: "black", Level: m.Level, Warnings: m.Warnings, Left: m.Warnings, Moves: m.Moves,
		Outcome: m.Outcome, Reason: m.Reason, GameID: m.GameID, Tally: m.Tally()}
	if m.White {
		v.Color = "white"
	}
	if v.Moves == nil {
		v.Moves = []string{}
	}
	if m.Warnings != play.Unlimited {
		v.Left = max(0, m.Warnings-m.Warned())
	}
	if m.Outcome == "" {
		return v, nil
	}
	all, err := s.store.Matches(ctx, compareWith+1)
	if err != nil {
		return v, err
	}
	v.Earlier = &earlier{}
	for _, o := range all {
		if o.StartedAt.Before(m.StartedAt) && o.Outcome != "" && v.Earlier.Games < compareWith {
			t := o.Tally()
			v.Earlier.Games++
			v.Earlier.Moves += t.Moves
			v.Earlier.Blunders += t.Blunders
			v.Earlier.Fixed += t.Fixed
		}
	}
	return v, nil
}

// lasting is a context for work that should finish even when a phone drops
// the connection, so that a move is never half made.
func lasting(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
}

// play gives the match in progress, if any, and what a new one can be.
func (s *Server) play(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := lasting(r)
	defer cancel()
	s.playing.Lock()
	defer s.playing.Unlock()
	last, err := s.store.Matches(ctx, 1)
	if err != nil {
		fail(w, err)
		return
	}
	out := map[string]any{"levels": play.Levels}
	if len(last) > 0 {
		m := last[0]
		if m.Outcome == "" && s.engineError == "" {
			// The computer still owes a move if something failed last time.
			if err := s.answer(ctx, m); err != nil {
				fail(w, err)
				return
			}
		}
		v, err := s.view(ctx, m)
		if err != nil {
			fail(w, err)
			return
		}
		out["match"] = v
	}
	reply(w, out)
}

func (s *Server) startMatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Color    string // white, black or anything else for a coin toss
		Level    int
		Warnings int
	}
	if !read(w, r, &in) {
		return
	}
	if in.Level < 0 || in.Level >= len(play.Levels) || in.Warnings < play.Unlimited || in.Warnings > 100 {
		problem(w, http.StatusBadRequest, "There is no such level.")
		return
	}
	if s.engineError != "" {
		problem(w, http.StatusServiceUnavailable, s.engineError)
		return
	}
	ctx, cancel := lasting(r)
	defer cancel()
	user, err := s.store.Username(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	if user == "" {
		problem(w, http.StatusConflict, "Set a username first.")
		return
	}
	s.playing.Lock()
	defer s.playing.Unlock()
	last, err := s.store.Matches(ctx, 1)
	if err != nil {
		fail(w, err)
		return
	}
	if len(last) > 0 && last[0].Outcome == "" {
		problem(w, http.StatusConflict, "You already have a game going. Finish it first.")
		return
	}
	m := &play.Match{StartedAt: time.Now(), Level: in.Level, Warnings: in.Warnings, White: rand.IntN(2) == 0}
	if in.Color == "white" || in.Color == "black" {
		m.White = in.Color == "white"
	}
	if err := s.store.AddMatch(ctx, m); err != nil {
		fail(w, err)
		return
	}
	s.answerAndShow(ctx, w, m)
}

// loadMatch finds a match that is still being played.
func (s *Server) loadMatch(ctx context.Context, w http.ResponseWriter, r *http.Request) *play.Match {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusBadRequest, "Bad game.")
		return nil
	}
	m, err := s.store.Match(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return nil
	}
	if err != nil || m.Outcome != "" {
		problem(w, http.StatusConflict, "This game is over.")
		return nil
	}
	return m
}

// playMove makes the player's move and the computer's reply. A blunder may
// come back as a warning instead, and is then only played when sent again
// with Anyway.
func (s *Server) playMove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UCI    string
		Ply    int // how many moves were played when this one was chosen
		Anyway bool
	}
	if !read(w, r, &in) {
		return
	}
	if s.engineError != "" {
		problem(w, http.StatusServiceUnavailable, s.engineError)
		return
	}
	ctx, cancel := lasting(r)
	defer cancel()
	s.playing.Lock()
	defer s.playing.Unlock()
	m := s.loadMatch(ctx, w, r)
	if m == nil {
		return
	}
	if in.Ply != len(m.Moves) || !m.Turn() {
		problem(w, http.StatusConflict, "This game has moved on, perhaps on another device.")
		return
	}
	g, err := m.Replay()
	if err != nil {
		fail(w, err)
		return
	}
	before := g.Position()
	if err := play.Push(g, in.UCI); err != nil {
		problem(w, http.StatusBadRequest, "That move is not legal here.")
		return
	}
	if !in.Anyway {
		try, why, err := s.blunder(ctx, before, g, in.UCI)
		if err != nil {
			fail(w, err)
			return
		}
		if try != nil {
			try.Ply = len(m.Moves) + 1
			known := false
			for _, t := range m.Tries {
				if t.Ply == try.Ply && t.UCI == try.UCI {
					known, try.Warned = true, t.Warned
				}
			}
			if !known {
				try.Warned = m.Warnings == play.Unlimited || m.Warned() < m.Warnings
				m.Tries = append(m.Tries, *try)
			}
			if try.Warned {
				if err := s.saveMatch(ctx, m); err != nil {
					fail(w, err)
					return
				}
				v, err := s.view(ctx, m)
				if err != nil {
					fail(w, err)
					return
				}
				reply(w, map[string]any{"match": v, "warning": map[string]any{"san": try.SAN, "note": why.Note, "threat": why.Threat}})
				return
			}
		}
	}
	m.Moves = append(m.Moves, in.UCI)
	m.Outcome, m.Reason = play.End(g)
	if err := s.saveMatch(ctx, m); err != nil {
		fail(w, err)
		return
	}
	s.answerAndShow(ctx, w, m)
}

func (s *Server) answerAndShow(ctx context.Context, w http.ResponseWriter, m *play.Match) {
	if err := s.answer(ctx, m); err != nil {
		fail(w, err)
		return
	}
	v, err := s.view(ctx, m)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{"match": v})
}

// answer makes the computer's move if it is its turn.
func (s *Server) answer(ctx context.Context, m *play.Match) error {
	if m.Outcome != "" || m.Turn() {
		return nil
	}
	g, err := m.Replay()
	if err != nil {
		return err
	}
	level := play.Levels[m.Level]
	lines, err := s.opponent.Analyse(ctx, g.Position().String(), level.Nodes, level.Lines())
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		return errors.New("engine returned no move")
	}
	uci := level.Pick(lines)
	if err := play.Push(g, uci); err != nil {
		return err
	}
	m.Moves = append(m.Moves, uci)
	m.Outcome, m.Reason = play.End(g)
	return s.saveMatch(ctx, m)
}

// saveMatch stores a match, and has it reviewed if it is over.
func (s *Server) saveMatch(ctx context.Context, m *play.Match) error {
	user, err := s.store.Username(ctx)
	if err != nil {
		return err
	}
	if err := s.store.SaveMatch(ctx, m, user, time.Now()); err != nil {
		return err
	}
	if m.Outcome != "" && s.engineError == "" {
		if err := s.reviewer.Add(ctx, m.GameID, presets["standard"]); err != nil {
			log.Printf("review match %d: %v", m.ID, err) // it can still be asked for
		}
	}
	return nil
}

func (s *Server) resign(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := lasting(r)
	defer cancel()
	s.playing.Lock()
	defer s.playing.Unlock()
	m := s.loadMatch(ctx, w, r)
	if m == nil {
		return
	}
	if m.Tally().Moves == 0 { // nothing worth keeping
		if err := s.store.DeleteMatch(ctx, m.ID); err != nil {
			fail(w, err)
			return
		}
		reply(w, map[string]any{})
		return
	}
	m.Outcome, m.Reason = "0-1", "resigned"
	if !m.White {
		m.Outcome = "1-0"
	}
	if err := s.saveMatch(ctx, m); err != nil {
		fail(w, err)
		return
	}
	v, err := s.view(ctx, m)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{"match": v})
}

// blunder checks the last move of g, and explains it if it was one. A chance
// that was missed does not count: saying so would give away that it is there.
func (s *Server) blunder(ctx context.Context, before *chess.Position, g *chess.Game, uci string) (*play.Try, review.Explanation, error) {
	var none review.Explanation
	outcome, reason := play.End(g)
	if reason == "checkmated" || len(before.ValidMoves()) == 1 {
		return nil, none, nil
	}
	lines, err := s.explorer.Analyse(ctx, before.String(), blunderNodes, 1)
	if err != nil {
		return nil, none, err
	}
	best := review.Readable(before, lines, 10)
	if len(best) == 0 || best[0].UCI == uci {
		return nil, none, nil
	}
	after := g.Position()
	var answer review.Line // a draw scores zero, which is right
	if outcome == "" {
		if lines, err = s.explorer.Analyse(ctx, after.String(), blunderNodes, 1); err != nil {
			return nil, none, err
		}
		readable := review.Readable(after, lines, 10)
		if len(readable) == 0 {
			return nil, none, errors.New("engine returned no line")
		}
		answer = readable[0]
	}
	loss := review.Loss(before, best[0], answer)
	if loss <= blunderLoss {
		return nil, none, nil
	}
	e, err := review.ExplainSlip(before.Turn(), before, uci, &best[0], &answer)
	if err != nil {
		return nil, none, err
	}
	switch {
	case outcome != "":
		e.Note, e.Threat = "It ends the game in a draw, and you are better than that.", nil
	case e.Cause == review.MissesMate, e.Cause == review.MissesMaterial, e.Cause == review.MissesTactic:
		return nil, none, nil
	}
	mv, err := chess.UCINotation{}.Decode(before, uci)
	if err != nil {
		return nil, none, err
	}
	return &play.Try{UCI: uci, SAN: chess.AlgebraicNotation{}.Encode(before, mv), FEN: after.String(), Loss: loss, Cause: e.Cause, Reply: answer}, e, nil
}
