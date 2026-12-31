package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nitai-b/chess-review/internal/play"
)

// Computer is the time class of games against the computer.
const Computer = "computer"

const matchColumns = `id, started_at, white, level, warnings, moves, tries, outcome, reason, COALESCE(game_id, 0)`

func scanMatch(scan func(...any) error) (*play.Match, error) {
	var m play.Match
	var at int64
	var moves, tries string
	if err := scan(&m.ID, &at, &m.White, &m.Level, &m.Warnings, &moves, &tries, &m.Outcome, &m.Reason, &m.GameID); err != nil {
		return nil, err
	}
	m.StartedAt, m.Moves = time.Unix(at, 0), strings.Fields(moves)
	return &m, json.Unmarshal([]byte(tries), &m.Tries)
}

// Matches returns the match in progress, if any, and then the newest ones, at
// most limit. Imported matches can be older than their ids suggest.
func (s *Store) Matches(ctx context.Context, limit int) ([]*play.Match, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+matchColumns+` FROM matches ORDER BY outcome = '' DESC, started_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*play.Match
	for rows.Next() {
		m, err := scanMatch(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) Match(ctx context.Context, id int64) (*play.Match, error) {
	m, err := scanMatch(s.db.QueryRowContext(ctx, `SELECT `+matchColumns+` FROM matches WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return m, err
}

// Tries returns the blunders tried in finished matches, by game.
func (s *Store) Tries(ctx context.Context) (map[int64][]play.Try, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT game_id, tries FROM matches WHERE game_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]play.Try{}
	for rows.Next() {
		var id int64
		var raw string
		var tries []play.Try
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &tries); err != nil {
			return nil, err
		}
		out[id] = tries
	}
	return out, rows.Err()
}

func (s *Store) AddMatch(ctx context.Context, m *play.Match) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO matches (started_at, white, level, warnings, moves, tries, outcome, reason)
		VALUES (?, ?, ?, ?, '', '[]', '', '')`, m.StartedAt.Unix(), m.White, m.Level, m.Warnings)
	if err != nil {
		return err
	}
	m.ID, err = res.LastInsertId()
	return err
}

func (s *Store) DeleteMatch(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM matches WHERE id = ?`, id)
	return err
}

// SaveMatch stores the moves of a match. One that is over also joins the
// player's games.
func (s *Store) SaveMatch(ctx context.Context, m *play.Match, player string, now time.Time) error {
	tries, err := json.Marshal(m.Tries)
	if err != nil {
		return err
	}
	if m.Tries == nil {
		tries = []byte("[]")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gameID any
	if m.Outcome != "" {
		var rating int // the last one known, which tells the coach who it talks to
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN white = ?1 THEN white_rating ELSE black_rating END FROM games
			WHERE (white = ?1 OR black = ?1) AND time_class <> ?2 ORDER BY end_time DESC LIMIT 1`, player, Computer).Scan(&rating)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		white, black := player, "Stockfish ("+play.Levels[m.Level].Name+")"
		whiteRating, blackRating := rating, 0
		if !m.White {
			white, black, whiteRating, blackRating = black, white, 0, rating
		}
		pgn, err := m.PGN(white, black)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO games
			(url, end_time, rated, time_class, time_control, white, white_rating, black, black_rating, outcome, reason, opening, pgn)
			VALUES (?, ?, 0, ?, '', ?, ?, ?, ?, ?, ?, '', ?)`,
			fmt.Sprintf("computer:%d", m.ID), now.Unix(), Computer, white, whiteRating, black, blackRating, m.Outcome, m.Reason, pgn)
		if err != nil {
			return err
		}
		if m.GameID, err = res.LastInsertId(); err != nil {
			return err
		}
		gameID = m.GameID
	}
	if _, err := tx.ExecContext(ctx, `UPDATE matches SET moves = ?, tries = ?, outcome = ?, reason = ?, game_id = ? WHERE id = ?`,
		strings.Join(m.Moves, " "), string(tries), m.Outcome, m.Reason, gameID, m.ID); err != nil {
		return err
	}
	return tx.Commit()
}
