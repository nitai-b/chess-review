package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestNotation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetUsername(ctx, "me")
	_, err = db.SaveMonth(ctx, "me", "2026/11", time.Now(), []chesscom.Game{{
		URL: "1", PGN: `1. e4 {[%clk 0:09:58]} 1... e5 {[%clk 0:09:55]} *`, EndTime: 1, Rules: "chess", TimeClass: "rapid",
		White: chesscom.Side{Username: "Ann", Result: "win"}, Black: chesscom.Side{Username: "Me", Result: "resigned"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: db}

	w := httptest.NewRecorder()
	s.notation(w, httptest.NewRequest("GET", "/api/notation", nil))
	var got struct {
		Games []struct{ Opponent, PGN string }
		Owed  map[string]int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Games) != 1 || got.Games[0].Opponent != "Ann" || got.Games[0].PGN != "1. e4 1... e5 *" || len(got.Owed) != 0 {
		t.Errorf("start: %+v", got)
	}

	for _, c := range []struct{ body, want string }{
		{`{"items":["c6","f6"]}`, `{"c6":2,"f6":2}`},
		{`{"items":["c6"]}`, `{"c6":4,"f6":2}`},
		{`{"items":["c6"]}`, `{"c6":4,"f6":2}`}, // no more than that
		{`{"items":["f6"],"right":true}`, `{"c6":4,"f6":1}`},
		{`{"items":["f6","castle"],"right":true}`, `{"c6":4}`}, // paid off
		{`{"items":["i9"]}`, `{"error":"Unknown item."}`},
		{`{"items":[]}`, `{"error":"Give one to four items."}`},
	} {
		w := httptest.NewRecorder()
		s.answerNotation(w, httptest.NewRequest("POST", "/api/notation", strings.NewReader(c.body)))
		if got := strings.TrimSpace(w.Body.String()); got != c.want {
			t.Errorf("%s: got %s, want %s", c.body, got, c.want)
		}
	}
}
