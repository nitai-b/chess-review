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
	// Only automatic jobs have these: they make way for requested ones.
	ctx    context.Context
	cancel context.CancelFunc
}

// Reviewer works through games one at a time, spreading each game's positions
// over several single-threaded engines. Games someone asked for go first. When
// there are none it picks unreviewed games itself, newest first, within the
// limits set for that.
type Reviewer struct {
	store   *store.Store
	path    string
	workers int

	mu     sync.Mutex
	paused time.Time // no automatic reviews before this, after a failure
	last   time.Time // when it last started on an older game by itself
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

// Interrupt drops the automatic review in progress, if any. The game is
// picked again later.
func (r *Reviewer) Interrupt() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.interrupt()
}

func (r *Reviewer) interrupt() {
	for _, j := range r.jobs {
		if j.cancel != nil && j.State == "running" {
			j.cancel()
			r.last = time.Time{}
		}
	}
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
	r.interrupt()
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
	wait, last := time.Until(r.paused), r.last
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
	limits, err := r.store.Auto(ctx)
	if err != nil {
		log.Printf("pick a game: %v", err)
		return nil, time.Minute
	}
	if !limits.On {
		return nil, time.Hour // turning it on wakes us
	}
	game, err := r.unreviewed(ctx, failed)
	if err != nil {
		log.Printf("pick a game: %v", err)
		return nil, time.Minute
	}
	if game == nil {
		return nil, time.Hour // a sync wakes us when there are new games
	}
	old := time.Since(time.Unix(game.EndTime, 0)) > recent
	if old {
		if limits.PerHour > 0 {
			if wait := time.Until(last.Add(time.Hour / time.Duration(limits.PerHour))); wait > 0 {
				return nil, wait
			}
		}
		if !idle(ctx) {
			r.mu.Lock()
			r.busy = true
			r.mu.Unlock()
			return nil, 30 * time.Second
		}
		// The settings may have changed during the look at the CPU.
		if now, err := r.store.Auto(ctx); err != nil || now != limits {
			return nil, time.Second
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.State == "queued" {
			return nil, 0 // someone asked for a game in the meantime
		}
	}
	job := &Job{GameID: game.ID, State: "running", Auto: true, nodes: presets["standard"]}
	job.ctx, job.cancel = context.WithCancel(ctx)
	if old {
		r.last = time.Now()
	}
	r.jobs = append(r.jobs, job)
	return job, 0
}

// unreviewed is the newest game without a review that is not too old to be
// picked, or nil.
func (r *Reviewer) unreviewed(ctx context.Context, skip map[int64]bool) (*store.Result, error) {
	user, err := r.store.Username(ctx)
	if err != nil || user == "" {
		return nil, err
	}
	since, err := r.store.Since(ctx, user, time.Now())
	if err != nil {
		return nil, err
	}
	games, err := r.store.Results(ctx, store.Filter{Username: user, Reviewed: "no", Since: since})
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
	dropped := job.ctx != nil && job.ctx.Err() != nil
	if job.cancel != nil {
		job.cancel()
	}
	if err != nil && !dropped {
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
		if engines, err = r.resize(engines, r.cores(ctx, job)); err == nil {
			work := ctx
			if job.ctx != nil {
				work = job.ctx
			}
			err = r.review(work, job, engines)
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

// cores is how many engines a job may use. The limit is for automatic ones.
func (r *Reviewer) cores(ctx context.Context, job *Job) int {
	if !job.Auto {
		return r.workers
	}
	limits, err := r.store.Auto(ctx)
	if err != nil {
		return 1
	}
	return min(r.workers, max(1, limits.Cores))
}

// resize starts or closes engines until there are n.
func (r *Reviewer) resize(engines []*engine.Engine, n int) ([]*engine.Engine, error) {
	for len(engines) > n {
		engines[len(engines)-1].Close()
		engines = engines[:len(engines)-1]
	}
	for len(engines) < n {
		e, err := engine.Start(r.path, 64)
		if err != nil {
			return engines, err
		}
		engines = append(engines, e)
	}
	return engines, nil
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
	path   string
	forget bool          // start every search with an empty memory
	turn   chan struct{} // holds a token while the engine is free
	e      *engine.Engine
	idle   *time.Timer
}

func NewExplorer(path string, forget bool) *Explorer {
	x := &Explorer{path: path, forget: forget, turn: make(chan struct{}, 1)}
	x.turn <- struct{}{}
	return x
}

func (x *Explorer) Analyse(ctx context.Context, fen string, nodes, lines int) ([]engine.Line, error) {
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
	var out []engine.Line
	var err error
	if x.forget {
		err = x.e.NewGame()
	}
	if err == nil {
		out, err = x.e.Analyse(ctx, fen, nil, nodes, lines)
	}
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
