package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// fakeEngine plays the first of a few moves that is legal in the test game. It
// thinks that a position with White's queen on h5 is lost for White.
const fakeEngine = `#!/bin/sh
while read -r line; do
  case "$line" in
    uci) echo uciok ;;
    isready) echo readyok ;;
    position*" b "*) side=b; pos=$line ;;
    position*) side=w; pos=$line ;;
    go*)
      cp=0
      case "$pos" in
        *"/4p2Q/"*b*) cp=900; move=g8f6 ;;
        *"/4P3/"*" b "*) move=e7e5 ;;
        *) move=g1f3 ;;
      esac
      [ $side = b ] && [ "$move" = e7e5 ] && case "$pos" in *"/4p3/4P3/"*) move=b8c6 ;; esac
      echo "info depth 1 multipv 1 score cp $cp pv $move"
      [ $move = g1f3 ] && echo "info depth 1 multipv 2 score cp 0 pv b1c3"
      echo "bestmove $move" ;;
  esac
done
`

func TestMatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "engine")
	if err := os.WriteFile(path, []byte(fakeEngine), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetUsername(ctx, "me")
	reviewer, err := NewReviewer(ctx, db, path, 1)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: db, reviewer: reviewer, explorer: NewExplorer(path, false), opponent: NewExplorer(path, true)}
	defer s.explorer.Close()
	defer s.opponent.Close()
	type answer struct {
		Match   *matchView
		Warning *struct{ SAN string }
		Error   string
	}
	call := func(method, path string, body any) (int, answer) {
		t.Helper()
		raw, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(raw)))
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("%s: %v in %s", path, err, w.Body)
		}
		return w.Code, a
	}
	type obj = map[string]any
	moves := func(a answer) string {
		t.Helper()
		if a.Match == nil {
			t.Fatalf("no match: %+v", a)
		}
		return strings.Join(a.Match.Moves, " ")
	}

	_, a := call("POST", "/api/play", obj{"color": "white", "level": 5, "warnings": 1})
	if moves(a) != "" || a.Match.Left != 1 {
		t.Fatalf("start: %+v", a.Match)
	}
	if code, _ := call("POST", "/api/play", obj{"color": "white"}); code != 409 {
		t.Errorf("started a second match: %d", code)
	}
	if _, a = call("POST", "/api/play/1/move", obj{"uci": "e2e4", "ply": 0}); moves(a) != "e2e4 e7e5" {
		t.Fatalf("reply: %s", moves(a))
	}
	if code, _ := call("POST", "/api/play/1/move", obj{"uci": "g1f3", "ply": 0}); code != 409 {
		t.Errorf("accepted a move for an older position: %d", code)
	}
	if code, _ := call("POST", "/api/play/1/move", obj{"uci": "e4e5", "ply": 2}); code != 400 {
		t.Errorf("accepted an illegal move: %d", code)
	}
	for range 2 { // asking again costs no second warning
		_, a = call("POST", "/api/play/1/move", obj{"uci": "d1h5", "ply": 2})
		if a.Warning == nil || a.Warning.SAN != "Qh5" || moves(a) != "e2e4 e7e5" || a.Match.Left != 0 {
			t.Fatalf("want a warning, got %+v %+v", a.Warning, a.Match)
		}
	}
	if _, a = call("POST", "/api/play/1/move", obj{"uci": "g1f3", "ply": 2}); a.Warning != nil || moves(a) != "e2e4 e7e5 g1f3 b8c6" {
		t.Fatalf("taken back: %+v %s", a.Warning, moves(a))
	}
	if _, a = call("GET", "/api/play", nil); moves(a) != "e2e4 e7e5 g1f3 b8c6" {
		t.Errorf("resumed at %s", moves(a))
	}
	_, a = call("POST", "/api/play/1/resign", nil)
	if a.Match.Outcome != "0-1" || a.Match.Tally != (play.Tally{Moves: 2, Blunders: 1, Fixed: 1}) || a.Match.Earlier == nil {
		t.Fatalf("resigned: %+v", a.Match)
	}
	if jobs := reviewer.Jobs(); len(jobs) != 1 || jobs[0].GameID != a.Match.GameID {
		t.Errorf("not up for review: %+v", jobs)
	}
	if n, _ := db.Count(ctx, store.Filter{Username: "me", Online: true}); n != 0 {
		t.Error("counted as an online game")
	}

	// The blunder that was taken back becomes a puzzle once there is a review.
	g, err := db.Game(ctx, a.Match.GameID)
	if err != nil || g.Black.Name != "Stockfish (Full strength)" || g.TimeClass != store.Computer {
		t.Fatalf("%+v %v", g, err)
	}
	parsed, err := review.Parse(g.PGN)
	if err != nil {
		t.Fatal(err)
	}
	rev := &review.Review{}
	for i, p := range parsed.Positions {
		rev.Positions = append(rev.Positions, review.Position{FEN: p.String(), Lines: []review.Line{{UCI: "g1f3", SAN: []string{"Nf3"}}}})
		if i > 0 {
			rev.Moves = append(rev.Moves, review.Move{SAN: parsed.SAN[i-1], UCI: parsed.UCI[i-1], Color: []string{"white", "black"}[(i-1)%2], Number: (i + 1) / 2, Class: review.Best})
		}
	}
	if err := db.SaveReview(ctx, g.ID, rev); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/practice", nil))
	var p struct{ Puzzle puzzle }
	json.Unmarshal(w.Body.Bytes(), &p)
	if p.Puzzle.Ply != 3 || p.Puzzle.Played != "Qh5" || !p.Puzzle.TakenBack {
		t.Errorf("puzzle: %s", w.Body)
	}

	// Every other answer offered has to count as one.
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/api/practice/%d/3/others", p.Puzzle.GameID), nil))
	var others struct{ Moves []review.Idea }
	json.Unmarshal(w.Body.Bytes(), &others)
	if w.Code != 200 || len(others.Moves) == 0 {
		t.Errorf("others: %d %s", w.Code, w.Body)
	}
	for _, m := range others.Moves {
		if m.UCI == "g1f3" || m.UCI == "d1h5" || m.Text == "" {
			t.Errorf("other answer: %+v", m)
		}
	}
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/practice/999/3/others", nil))
	if w.Code != 404 {
		t.Errorf("others of no game: %d", w.Code)
	}

	// A match that is given up before the first move leaves no trace.
	if _, a = call("POST", "/api/play", obj{"color": "white", "level": 5}); a.Match == nil {
		t.Fatal("could not start again")
	}
	if _, a = call("POST", "/api/play/2/resign", nil); a.Match != nil {
		t.Errorf("kept: %+v", a.Match)
	}
	if code, _ := call("POST", "/api/play/1/move", obj{"uci": "f1c4", "ply": 4}); code != 409 {
		t.Errorf("moved in a finished match: %d", code)
	}
}
