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
	db.SetAuto(ctx, store.Auto{Cores: 1})
	if j, _ := r.pick(ctx); j != nil {
		t.Error("picked a game while turned off")
	}
}

func TestReviewerLimits(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetUsername(ctx, "me")
	old := time.Now().Add(-48 * time.Hour).Unix()
	var games []chesscom.Game
	for i, url := range []string{"a", "b"} {
		games = append(games, chesscom.Game{URL: url, PGN: "1. e4 *", EndTime: old - int64(i), Rules: "chess", White: chesscom.Side{Username: "me", Result: "win"}, Black: chesscom.Side{Username: "ann"}})
	}
	if _, err := db.SaveMonth(ctx, "me", "2026/12", time.Now(), games); err != nil {
		t.Fatal(err)
	}
	r, err := NewReviewer(ctx, db, "engine", 3)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := db.Auto(ctx); err != nil || a != (store.Auto{On: true, PerHour: 10, Cores: 1}) {
		t.Fatalf("defaults: %+v %v", a, err)
	}

	r.last = time.Now()
	if j, wait := r.pick(ctx); j != nil || wait < 5*time.Minute || wait > 6*time.Minute {
		t.Errorf("10 an hour is one every 6 minutes, got %+v %v", j, wait)
	}
	// An automatic review steps aside for a requested one, without failing.
	auto := &Job{GameID: 1, State: "running", Auto: true}
	auto.ctx, auto.cancel = context.WithCancel(ctx)
	r.jobs = append(r.jobs, auto)
	if r.cores(ctx, auto) != 1 || r.cores(ctx, &Job{}) != 3 {
		t.Error("the core limit is for automatic reviews only")
	}
	if err := r.Add(ctx, 2, 123); err != nil {
		t.Fatal(err)
	}
	if auto.ctx.Err() == nil {
		t.Error("the automatic review kept running")
	}
	r.finish(auto, context.Canceled)
	if jobs := r.Jobs(); len(jobs) != 1 || jobs[0].GameID != 2 || !r.paused.IsZero() {
		t.Errorf("want only the requested game, got %+v", jobs)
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
