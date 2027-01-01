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
	// Older is the history setting that would bring in the next older games,
	// or nil if there are none left to fetch.
	Older *int `json:"older,omitempty"`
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
func (s *Syncer) Start(username string) { s.start(username, false) }

// Restart begins a sync even if one is running, which may have missed a change
// of the settings.
func (s *Syncer) Restart(username string) { s.start(username, true) }

func (s *Syncer) start(username string, again bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running && s.user == username && !again {
		return
	}
	var older *int // still true until this sync knows better
	if s.user == username {
		older = s.status.Older
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.run++
	run := s.run
	s.user, s.cancel, s.status = username, cancel, SyncStatus{Running: true, Older: older}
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
	history, err := s.store.History(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	total := 0
	for _, m := range months {
		if !complete(m, fetched[m]) && within(m, history, now) {
			total++
		}
	}
	report(func(st *SyncStatus) { st.Total = total })
	i := len(months) - 1
	for ; i >= 0; i-- { // newest first
		m := months[i]
		if !within(m, history, now) {
			// Older months are only for players with few games.
			since, err := s.store.Since(ctx, username, now)
			if err != nil {
				return err
			}
			if monthStart(m).Unix() < since {
				break
			}
		}
		if complete(m, fetched[m]) {
			continue
		}
		report(func(st *SyncStatus) { st.Total = max(st.Total, st.Done+1) })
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
	for ; i >= 0 && complete(months[i], fetched[months[i]]); i-- {
	}
	var older *int
	if i >= 0 {
		older = new(reach(months[i], history, now))
	}
	report(func(st *SyncStatus) { st.Older = older })
	return nil
}

// histories are the choices in the app, in months.
var histories = []int{3, 6, 12}

// reach is the first choice beyond the current one that includes a month, or
// 0 for everything.
func reach(month string, history int, now time.Time) int {
	for _, h := range histories {
		if h > history && within(month, h, now) {
			return h
		}
	}
	return 0
}

// within reports whether a month is in a history of that many months.
func within(month string, history int, now time.Time) bool {
	return history == 0 || !monthStart(month).Before(store.HistoryStart(history, now))
}

func monthStart(month string) time.Time {
	t, _ := time.Parse("2006/01", month)
	return t
}

// complete reports whether a month was downloaded after it ended, so it cannot
// have gained games since. The spare day covers chess.com's caching.
func complete(month string, fetched time.Time) bool {
	start, err := time.Parse("2006/01", month)
	return err == nil && fetched.After(start.AddDate(0, 1, 1))
}
