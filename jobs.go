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
	nodes  int
}

// Reviewer works through queued games one at a time, spreading each game's
// positions over several single-threaded engines.
type Reviewer struct {
	store   *store.Store
	path    string
	workers int

	mu   sync.Mutex
	jobs []*Job // waiting and running jobs in order, plus failed ones
	wake chan struct{}
}

func NewReviewer(s *store.Store, enginePath string, workers int) *Reviewer {
	return &Reviewer{store: s, path: enginePath, workers: workers, wake: make(chan struct{}, 1)}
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

func (r *Reviewer) Add(gameID int64, nodes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.jobs[:0]
	for _, j := range r.jobs {
		if j.GameID == gameID && j.State != "failed" {
			return // already on its way
		}
		if j.GameID != gameID {
			kept = append(kept, j)
		}
	}
	r.jobs = append(kept, &Job{GameID: gameID, State: "queued", nodes: nodes})
	select {
	case r.wake <- struct{}{}:
	default:
	}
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

func (r *Reviewer) finish(job *Job, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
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
			stop()
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
			}
			continue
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
