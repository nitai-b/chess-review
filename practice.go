package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/practice"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// goodEnough is the win chance a practice answer may give up and still count,
// the same limit as a good move in a review.
const goodEnough = 0.05

// puzzle is a position from a game where the player went wrong.
type puzzle struct {
	GameID   int64  `json:"gameId"`
	Ply      int    `json:"ply"`
	FEN      string `json:"fen"`
	LastMove string `json:"lastMove,omitempty"` // UCI
	Color    string `json:"color"`
	Number   int    `json:"number"`
	Played   string `json:"played"`
	Opponent string `json:"opponent"`
	EndTime  int64  `json:"endTime"`
	Streak   int    `json:"streak"`
	Attempts int    `json:"attempts"`
}

func (s *Server) nextPractice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, err := s.store.Username(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	results, err := s.store.Results(ctx, store.Filter{Username: user, Reviewed: "yes"})
	if err != nil {
		fail(w, err)
		return
	}
	digests, err := s.digests.For(ctx, s.store, results)
	if err != nil {
		if ctx.Err() == nil {
			fail(w, err)
		}
		return
	}
	seen, err := s.store.Practice(ctx)
	if err != nil {
		fail(w, err)
		return
	}

	q := r.URL.Query()
	theme := review.Cause(q.Get("theme"))
	var items []practice.Item
	byID := map[int64]store.Result{}
	for _, g := range results {
		byID[g.ID] = g
		for _, slip := range digests[g.ID].Slips() {
			if theme == "" || theme == slip.Cause {
				items = append(items, practice.Item{Key: practice.Key{GameID: g.ID, Ply: slip.Ply}, Loss: slip.Loss})
			}
		}
	}
	var skip practice.Key
	skip.GameID, _ = strconv.ParseInt(q.Get("skipGame"), 10, 64)
	skip.Ply, _ = strconv.Atoi(q.Get("skipPly"))
	item, counts := practice.Next(items, seen, skip, time.Now())
	if item == nil {
		reply(w, map[string]any{"counts": counts})
		return
	}

	rev, err := s.store.Review(ctx, item.GameID)
	if err != nil {
		fail(w, err)
		return
	}
	g, m := byID[item.GameID], rev.Moves[item.Ply-1]
	p := puzzle{
		GameID: item.GameID, Ply: item.Ply, FEN: rev.Positions[item.Ply-1].FEN, Color: m.Color, Number: m.Number, Played: m.SAN,
		Opponent: g.Opponent, EndTime: g.EndTime, Streak: seen[item.Key].Streak, Attempts: seen[item.Key].Attempts,
	}
	if item.Ply > 1 {
		p.LastMove = rev.Moves[item.Ply-2].UCI
	}
	reply(w, map[string]any{"counts": counts, "puzzle": p})
}

// verdict is the answer to a practice attempt. Better and Played are only
// given once the position is settled, so a wrong try does not spoil it.
type verdict struct {
	Correct bool                `json:"correct"`
	Best    bool                `json:"best"`
	Note    string              `json:"note,omitempty"`
	Threat  *review.Idea        `json:"threat,omitempty"`
	Better  *review.Idea        `json:"better,omitempty"`
	Played  *review.Explanation `json:"played,omitempty"`
}

func (s *Server) answerPractice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		UCI   string // empty to give up and see the answer
		Retry bool   // only the first attempt counts
	}
	if !read(w, r, &in) {
		return
	}
	id, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ply, err2 := strconv.Atoi(r.PathValue("ply"))
	if err1 != nil || err2 != nil {
		problem(w, http.StatusBadRequest, "Bad position.")
		return
	}
	rev, err := s.store.Review(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		fail(w, err)
		return
	}
	if err != nil || ply < 1 || ply > len(rev.Moves) || len(rev.Positions[ply-1].Lines) == 0 {
		problem(w, http.StatusNotFound, "There is no such position.")
		return
	}
	best := rev.Positions[ply-1].Lines[0]
	opt, err := chess.FEN(rev.Positions[ply-1].FEN)
	if err != nil {
		fail(w, err)
		return
	}
	before := chess.NewGame(opt).Position()

	v := &verdict{}
	if in.UCI != "" {
		legal := false
		for _, m := range before.ValidMoves() {
			legal = legal || m.String() == in.UCI
		}
		if !legal {
			problem(w, http.StatusBadRequest, "That move is not legal here.")
			return
		}
		if v, err = s.judge(ctx, before, in.UCI, best); err != nil {
			if ctx.Err() == nil {
				fail(w, err)
			}
			return
		}
	}
	if v.Correct || in.UCI == "" {
		slip := &rev.Moves[ply-1]
		rev.Explain(func(m review.Move) bool { return m.Number == slip.Number && m.Color == slip.Color })
		v.Played, v.Better = &slip.Explanation, slip.Better
	}
	if !in.Retry {
		key := practice.Key{GameID: id, Ply: ply}
		seen, err := s.store.Practice(ctx)
		if err == nil {
			err = s.store.SavePractice(ctx, key, seen[key].Answer(v.Correct, time.Now()))
		}
		if err != nil {
			fail(w, err)
			return
		}
	}
	reply(w, v)
}

// judge accepts the engine's move, or any other that keeps the win chance.
func (s *Server) judge(ctx context.Context, before *chess.Position, uci string, best review.Line) (*verdict, error) {
	if uci == best.UCI {
		return &verdict{Correct: true, Best: true}, nil
	}
	m, err := chess.UCINotation{}.Decode(before, uci)
	if err != nil {
		return nil, err
	}
	after := before.Update(m)
	var answer review.Line // a drawn position scores zero, which is right
	switch after.Status() {
	case chess.Checkmate:
		return &verdict{Correct: true}, nil
	case chess.NoMethod:
		if s.engineError != "" {
			return nil, errors.New(s.engineError)
		}
		lines, err := s.explorer.Analyse(ctx, after.String(), 1)
		if err != nil {
			return nil, err
		}
		readable := review.Readable(after, lines, 10)
		if len(readable) == 0 {
			return nil, errors.New("engine returned no line")
		}
		answer = readable[0]
	}
	if review.Loss(before, best, answer) <= goodEnough {
		return &verdict{Correct: true}, nil
	}
	e, err := review.ExplainSlip(before, uci, &best, &answer)
	if err != nil {
		return nil, err
	}
	switch e.Cause {
	case review.MissesMate, review.MissesMaterial, review.MissesTactic:
		e.Note = "There is something stronger." // the real note names the answer
	}
	return &verdict{Note: e.Note, Threat: e.Threat}, nil
}
