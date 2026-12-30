package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/patterns"
	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/practice"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// goodEnough is the win chance a practice answer may give up and still count,
// the same limit as a good move in a review.
const goodEnough = 0.05

// puzzle is a position from a game where the player went wrong.
type puzzle struct {
	GameID    int64  `json:"gameId"`
	Ply       int    `json:"ply"`
	FEN       string `json:"fen"`
	LastMove  string `json:"lastMove,omitempty"` // UCI
	Color     string `json:"color"`
	Number    int    `json:"number"`
	Played    string `json:"played"`
	TakenBack bool   `json:"takenBack"` // tried against the computer, but not played
	Opponent  string `json:"opponent"`
	EndTime   int64  `json:"endTime"`
	Streak    int    `json:"streak"`
	Attempts  int    `json:"attempts"`
}

// mistakes lists the positions to practise, newest game first. Blunders that
// were taken back after a warning count as well.
func mistakes(results []store.Result, digests map[int64]*patterns.Digest, tries map[int64][]play.Try, theme review.Cause) []practice.Item {
	var items []practice.Item
	for _, g := range results {
		d := digests[g.ID]
		if d == nil {
			continue
		}
		have := map[int]bool{}
		for _, slip := range d.Slips() {
			have[slip.Ply] = true
			if theme == "" || theme == slip.Cause {
				items = append(items, practice.Item{Key: practice.Key{GameID: g.ID, Ply: slip.Ply}, Loss: slip.Loss})
			}
		}
		for _, t := range tries[g.ID] {
			if !have[t.Ply] && t.Ply <= d.Plies() && (theme == "" || theme == t.Cause) {
				items = append(items, practice.Item{Key: practice.Key{GameID: g.ID, Ply: t.Ply}, Loss: t.Loss})
			}
			have[t.Ply] = true
		}
	}
	return items
}

// lesson is a game's review for practising one position. If the mistake made
// there was taken back, it takes the place of the move that was played.
func (s *Server) lesson(ctx context.Context, id int64, ply int) (r *review.Review, takenBack bool, err error) {
	if r, err = s.store.Review(ctx, id); err != nil || ply < 1 || ply > len(r.Moves) || patterns.IsSlip(r.Moves[ply-1].Class) {
		return r, false, err
	}
	tries, err := s.store.Tries(ctx)
	for _, t := range tries[id] {
		if t.Ply == ply {
			m := &r.Moves[ply-1]
			*m = review.Move{SAN: t.SAN, UCI: t.UCI, Color: m.Color, Number: m.Number, Class: review.Blunder, Loss: t.Loss}
			r.Positions[ply] = review.Position{FEN: t.FEN, Score: t.Reply.Score, Lines: []review.Line{t.Reply}}
			return r, true, err
		}
	}
	return r, false, err
}

// history loads the player's games with the digests of the reviewed ones.
func (s *Server) history(ctx context.Context) ([]store.Result, map[int64]*patterns.Digest, error) {
	user, err := s.store.Username(ctx)
	if err != nil {
		return nil, nil, err
	}
	results, err := s.store.Results(ctx, store.Filter{Username: user})
	if err != nil {
		return nil, nil, err
	}
	digests, err := s.digests.For(ctx, s.store, results)
	return results, digests, err
}

func (s *Server) nextPractice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	results, digests, err := s.history(ctx)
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

	today, err := s.store.PracticeDays(ctx, time.Now())
	if err != nil {
		fail(w, err)
		return
	}

	q := r.URL.Query()
	tries, err := s.store.Tries(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	items := mistakes(results, digests, tries, review.Cause(q.Get("theme")))
	var skip practice.Key
	skip.GameID, _ = strconv.ParseInt(q.Get("skipGame"), 10, 64)
	skip.Ply, _ = strconv.Atoi(q.Get("skipPly"))
	item, counts := practice.Next(items, seen, skip, time.Now())
	if item == nil {
		reply(w, map[string]any{"counts": counts, "today": today})
		return
	}

	rev, takenBack, err := s.lesson(ctx, item.GameID, item.Ply)
	if err != nil {
		fail(w, err)
		return
	}
	g := results[slices.IndexFunc(results, func(g store.Result) bool { return g.ID == item.GameID })]
	m := rev.Moves[item.Ply-1]
	p := puzzle{
		GameID: item.GameID, Ply: item.Ply, FEN: rev.Positions[item.Ply-1].FEN, Color: m.Color, Number: m.Number, Played: m.SAN, TakenBack: takenBack,
		Opponent: g.Opponent, EndTime: g.EndTime, Streak: seen[item.Key].Streak, Attempts: seen[item.Key].Attempts,
	}
	if item.Ply > 1 {
		p.LastMove = rev.Moves[item.Ply-2].UCI
	}
	reply(w, map[string]any{"counts": counts, "today": today, "puzzle": p})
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
	rev, _, err := s.lesson(ctx, id, ply)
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
		rev.Explain(before.Turn(), func(m review.Move) bool { return m.Number == slip.Number && m.Color == slip.Color })
		v.Played, v.Better = &slip.Explanation, slip.Better
	}
	if !in.Retry {
		key := practice.Key{GameID: id, Ply: ply}
		seen, err := s.store.Practice(ctx)
		if err == nil {
			err = s.store.SavePractice(ctx, key, seen[key].Answer(v.Correct, time.Now()), time.Now())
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
		lines, err := s.explorer.Analyse(ctx, after.String(), presets["standard"], 1)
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
	e, err := review.ExplainSlip(before.Turn(), before, uci, &best, &answer)
	if err != nil {
		return nil, err
	}
	switch e.Cause {
	case review.MissesMate, review.MissesMaterial, review.MissesTactic:
		e.Note = "There is something stronger." // the real note names the answer
	}
	return &verdict{Note: e.Note, Threat: e.Threat}, nil
}
