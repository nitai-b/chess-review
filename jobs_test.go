package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestReviewerPicks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	game := func(url string, end int64) chesscom.Game {
		return chesscom.Game{URL: url, PGN: "1. e4 *", EndTime: end, Rules: "chess", White: chesscom.Side{Username: "me", Result: "win"}, Black: chesscom.Side{Username: "ann"}}
	}
	if _, err := db.SaveMonth(ctx, "me", "2026/12", time.Now(), []chesscom.Game{game("a", now-20), game("b", now-10), game("c", now-30)}); err != nil {
		t.Fatal(err)
	}
	r, err := NewReviewer(ctx, db, "engine", 1)
	if err != nil {
		t.Fatal(err)
	}
	if j, _ := r.pick(ctx); j != nil {
		t.Error("picked a game without a username")
	}
	db.SetUsername(ctx, "me")

	j, _ := r.pick(ctx)
	if j == nil || j.GameID != 2 || !j.Auto {
		t.Fatalf("want the newest game, got %+v", j)
	}
	r.finish(j, context.DeadlineExceeded)
	if j, wait := r.pick(ctx); j != nil || wait <= time.Minute {
		t.Errorf("should pause after a failure, got %+v %v", j, wait)
	}
	r.paused = time.Time{}
	if j, _ = r.pick(ctx); j == nil || j.GameID != 1 {
		t.Fatalf("want the next game after a failed one, got %+v", j)
	}
	r.finish(j, nil)

	if err := r.Add(ctx, 3, 123); err != nil {
		t.Fatal(err)
	}
	if j, wait := r.pick(ctx); j != nil || wait != 0 {
		t.Errorf("a requested game goes first, got %+v %v", j, wait)
	}
	// The request survives a restart, and is gone once it is done.
	db.Close()
	if db, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if r, err = NewReviewer(ctx, db, "engine", 1); err != nil {
		t.Fatal(err)
	}
	j = r.take()
	if j == nil || j.GameID != 3 || j.nodes != 123 {
		t.Fatalf("queue lost: %+v", j)
	}
	r.finish(j, nil)
	if q, _ := db.Queue(ctx); len(q) != 0 {
		t.Errorf("queue: %+v", q)
	}
	db.SetAuto(ctx, false)
	if j, _ := r.pick(ctx); j != nil {
		t.Error("picked a game while turned off")
	}
}

func TestParseCPU(t *testing.T) {
	busy, total, ok := parseCPU("cpu  10 500 5 1000 20 1 2 0 0 0\ncpu0 1 1 1 1 1 1 1 1\n")
	if !ok || busy != 18 || total != 1538 {
		t.Errorf("%d %d %v", busy, total, ok)
	}
	if _, _, ok := parseCPU("nonsense"); ok {
		t.Error("accepted nonsense")
	}
}
