package main

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/store"
)

type SyncStatus struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Added   int    `json:"added"`
	Error   string `json:"error,omitempty"`
	At      int64  `json:"at,omitempty"` // when the last sync finished
}

// Syncer downloads games in the background, one player at a time.
type Syncer struct {
	ctx   context.Context
	api   *chesscom.Client
	store *store.Store
	done  func() // called after each sync

	mu     sync.Mutex
	run    int // identifies the current sync; older ones may not report
	user   string
	cancel context.CancelFunc
	status SyncStatus
}

func (s *Syncer) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Start begins a sync. One already running for the same player carries on;
// one for another player is dropped.
func (s *Syncer) Start(username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running && s.user == username {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.run++
	run := s.run
	s.user, s.cancel, s.status = username, cancel, SyncStatus{Running: true}
	report := func(change func(*SyncStatus)) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.run == run {
			change(&s.status)
		}
	}
	go func() {
		defer cancel()
		err := s.sync(ctx, username, report)
		report(func(st *SyncStatus) {
			st.Running, st.At = false, time.Now().Unix()
			if err != nil {
				st.Error = err.Error()
				log.Printf("sync: %v", err)
			}
		})
		s.done()
	}()
}

// Repeat syncs the current player now and then again at every interval.
func (s *Syncer) Repeat(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if user, err := s.store.Username(s.ctx); err != nil {
			log.Printf("sync: %v", err)
		} else if user != "" {
			s.Start(user)
		}
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Syncer) sync(ctx context.Context, username string, report func(func(*SyncStatus))) error {
	months, err := s.api.Months(ctx, username)
	if err != nil {
		return err
	}
	fetched, err := s.store.FetchedMonths(ctx, username)
	if err != nil {
		return err
	}
	var todo []string
	for i := len(months) - 1; i >= 0; i-- { // newest first
		if !complete(months[i], fetched[months[i]]) {
			todo = append(todo, months[i])
		}
	}
	report(func(st *SyncStatus) { st.Total = len(todo) })
	for _, m := range todo {
		at := time.Now()
		games, err := s.api.Games(ctx, username, m)
		if err != nil {
			return err
		}
		added, err := s.store.SaveMonth(ctx, username, m, at, games)
		if err != nil {
			return err
		}
		report(func(st *SyncStatus) { st.Done++; st.Added += added })
	}
	return nil
}

// complete reports whether a month was downloaded after it ended, so it cannot
// have gained games since. The spare day covers chess.com's caching.
func complete(month string, fetched time.Time) bool {
	start, err := time.Parse("2006/01", month)
	return err == nil && fetched.After(start.AddDate(0, 1, 1))
}
