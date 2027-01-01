package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// EnoughGames is how many games to have even if that means going back further
// than asked for. Habits and practice say little with fewer.
const EnoughGames = 50

// MaxHistory is the longest limited history, in months.
const MaxHistory = 600

// History is how many months back games are fetched and reviewed without being
// asked for, or 0 for all of them.
func (s *Store) History(ctx context.Context) (int, error) {
	v, err := s.setting(ctx, "history")
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.Atoi(v)
}

func (s *Store) SetHistory(ctx context.Context, months int) error {
	return s.set(ctx, "history", strconv.Itoa(months))
}

// HistoryStart is the first day of a history of that many months. The current
// month comes on top, and months are whole because chess.com serves them so.
func HistoryStart(months int, now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month()-time.Month(months), 1, 0, 0, 0, 0, time.UTC)
}

// Since is the earliest end time of the games that are fetched and reviewed
// without being asked for, or 0 for all. It reaches back until there are
// EnoughGames.
func (s *Store) Since(ctx context.Context, username string, now time.Time) (int64, error) {
	months, err := s.History(ctx)
	if err != nil || months == 0 {
		return 0, err
	}
	from, args := Filter{Username: username, Online: true}.from()
	var end int64
	err = s.db.QueryRowContext(ctx, `SELECT g.end_time`+from+` ORDER BY g.end_time DESC LIMIT 1 OFFSET ?`, append(args, EnoughGames-1)...).Scan(&end)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return min(HistoryStart(months, now).Unix(), HistoryStart(0, time.Unix(end, 0)).Unix()), err
}
