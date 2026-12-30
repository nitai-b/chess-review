package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

// presets are search nodes per position. Nodes, unlike time, give the same
// result whether or not the machine is busy.
var presets = map[string]int{"quick": 150_000, "standard": 500_000, "deep": 2_000_000}

type Job struct {
	GameID int64  `json:"gameId"`
	State  string `json:"state"` // queued, running or failed
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	Error  string `json:"error,omitempty"`
	Auto   bool   `json:"auto"` // picked by the app, not asked for
	nodes  int
}

// Reviewer works through games one at a time, spreading each game's positions
// over several single-threaded engines. Games someone asked for go first. When
// there are none it picks unreviewed games itself, newest first.
type Reviewer struct {
	store   *store.Store
	path    string
	workers int

	mu     sync.Mutex
	paused time.Time // no automatic reviews before this, after a failure
	busy   bool      // older games are waiting for the computer to be idle
	jobs   []*Job    // waiting and running jobs in order, plus failed ones
	wake   chan struct{}
}

// recent is how old a game may be to be reviewed at once. Older ones wait
// until the computer has nothing better to do.
const recent = 24 * time.Hour

func NewReviewer(ctx context.Context, s *store.Store, enginePath string, workers int) (*Reviewer, error) {
	r := &Reviewer{store: s, path: enginePath, workers: workers, wake: make(chan struct{}, 1)}
	queue, err := s.Queue(ctx)
	for _, q := range queue {
		r.jobs = append(r.jobs, &Job{GameID: q.GameID, State: "queued", nodes: q.Nodes})
	}
	return r, err
}

// Wake makes the reviewer look for work now.
func (r *Reviewer) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Busy reports whether older games are waiting for the computer to be idle.
func (r *Reviewer) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy
}

func (r *Reviewer) Jobs() []Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Job, len(r.jobs))
	for i, j := range r.jobs {
		out[i] = *j
	}
	return out
}

func (r *Reviewer) Add(ctx context.Context, gameID int64, nodes int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.jobs[:0]
	for _, j := range r.jobs {
		if j.GameID == gameID && j.State != "failed" {
			return nil // already on its way
		}
		if j.GameID != gameID {
			kept = append(kept, j)
		}
	}
	r.jobs = kept
	if err := r.store.Enqueue(ctx, store.Queued{GameID: gameID, Nodes: nodes}); err != nil {
		return err
	}
	r.jobs = append(r.jobs, &Job{GameID: gameID, State: "queued", nodes: nodes})
	r.Wake()
	return nil
}

func (r *Reviewer) take() *Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.State == "queued" {
			j.State = "running"
			return j
		}
	}
	return nil
}

// pick chooses a game nobody asked for. Without one it says how long to wait
// before looking again.
func (r *Reviewer) pick(ctx context.Context) (*Job, time.Duration) {
	r.mu.Lock()
	r.busy = false
	wait := time.Until(r.paused)
	failed := map[int64]bool{}
	for _, j := range r.jobs {
		failed[j.GameID] = true
	}
	r.mu.Unlock()
	if r.path == "" {
		return nil, time.Hour
	}
	if wait > 0 {
		return nil, wait
	}
	game, err := r.unreviewed(ctx, failed)
	if err != nil {
		log.Printf("pick a game: %v", err)
		return nil, time.Minute
	}
	if game == nil {
		return nil, time.Hour // a sync wakes us when there are new games
	}
	if time.Since(time.Unix(game.EndTime, 0)) > recent && !idle(ctx) {
		r.mu.Lock()
		r.busy = true
		r.mu.Unlock()
		return nil, 30 * time.Second
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.State == "queued" {
			return nil, 0 // someone asked for a game in the meantime
		}
	}
	job := &Job{GameID: game.ID, State: "running", Auto: true, nodes: presets["standard"]}
	r.jobs = append(r.jobs, job)
	return job, 0
}

// unreviewed is the newest game without a review, or nil.
func (r *Reviewer) unreviewed(ctx context.Context, skip map[int64]bool) (*store.Result, error) {
	on, err := r.store.Auto(ctx)
	if err != nil || !on {
		return nil, err
	}
	user, err := r.store.Username(ctx)
	if err != nil || user == "" {
		return nil, err
	}
	games, err := r.store.Results(ctx, store.Filter{Username: user, Reviewed: "no"})
	for _, g := range games {
		if !skip[g.ID] {
			return &g, err
		}
	}
	return nil, err
}

func (r *Reviewer) finish(job *Job, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !job.Auto {
		if err := r.store.Dequeue(context.Background(), job.GameID); err != nil {
			log.Printf("review queue: %v", err)
		}
	}
	if err != nil {
		if job.Auto {
			r.paused = time.Now().Add(5 * time.Minute) // do not burn through every game
		}
		log.Printf("review game %d: %v", job.GameID, err)
		job.State, job.Error = "failed", err.Error()
		return
	}
	for i, j := range r.jobs {
		if j == job {
			r.jobs = append(r.jobs[:i], r.jobs[i+1:]...)
			return
		}
	}
}

// Run processes jobs until ctx ends. Engines only live while there is work.
func (r *Reviewer) Run(ctx context.Context) {
	var engines []*engine.Engine
	stop := func() {
		for _, e := range engines {
			e.Close()
		}
		engines = nil
	}
	defer stop()
	for {
		job := r.take()
		if job == nil {
			var wait time.Duration
			if job, wait = r.pick(ctx); job == nil {
				if wait > 0 {
					stop()
				}
				select {
				case <-ctx.Done():
					return
				case <-r.wake:
				case <-time.After(wait):
				}
				continue
			}
		}
		var err error
		if engines == nil {
			engines, err = r.start()
		}
		if err == nil {
			err = r.review(ctx, job, engines)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			stop() // an engine may have died
		}
		r.finish(job, err)
	}
}

func (r *Reviewer) start() ([]*engine.Engine, error) {
	var out []*engine.Engine
	for range r.workers {
		e, err := engine.Start(r.path, 64)
		if err != nil {
			for _, e := range out {
				e.Close()
			}
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Reviewer) review(ctx context.Context, job *Job, engines []*engine.Engine) error {
	g, err := r.store.Game(ctx, job.GameID)
	if err != nil {
		return err
	}
	parsed, err := review.Parse(g.PGN)
	if err != nil {
		return err
	}
	for _, e := range engines {
		if err := e.NewGame(); err != nil {
			return err
		}
	}
	result, err := parsed.Run(ctx, engines, job.nodes, func(done, total int) {
		r.mu.Lock()
		defer r.mu.Unlock()
		job.Done, job.Total = max(job.Done, done), total
	})
	if err != nil {
		return err
	}
	return r.store.SaveReview(ctx, job.GameID, result)
}

// Explorer answers one-off questions about positions with a single engine,
// which it shuts down when nobody has asked for a while.
type Explorer struct {
	path string
	turn chan struct{} // holds a token while the engine is free
	e    *engine.Engine
	idle *time.Timer
}

func NewExplorer(path string) *Explorer {
	x := &Explorer{path: path, turn: make(chan struct{}, 1)}
	x.turn <- struct{}{}
	return x
}

func (x *Explorer) Analyse(ctx context.Context, fen string, lines int) ([]engine.Line, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-x.turn:
	}
	defer func() { x.turn <- struct{}{} }()
	if x.idle != nil {
		x.idle.Stop()
	}
	if x.e == nil {
		e, err := engine.Start(x.path, 64)
		if err != nil {
			return nil, fmt.Errorf("start engine: %w", err)
		}
		x.e = e
	}
	x.idle = time.AfterFunc(2*time.Minute, x.Close)
	out, err := x.e.Analyse(ctx, fen, nil, 500_000, lines)
	if err != nil && !errors.Is(err, context.Canceled) {
		x.e.Close()
		x.e = nil
	}
	return out, err
}

func (x *Explorer) Close() {
	<-x.turn
	defer func() { x.turn <- struct{}{} }()
	if x.e != nil {
		x.e.Close()
		x.e = nil
	}
}
