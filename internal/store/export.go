package store

import (
	"archive/zip"
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"time"

	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/review"
)

// An export is a zip file with these three files. Everything that belongs to a
// game is on its line, so that no line depends on another.
const (
	manifestFile = "manifest.json"
	progressFile = "progress.json"
	gamesFile    = "games.jsonl"

	exportFormat  = "chess-review-export"
	exportVersion = 1
)

// Counts says how much is in an export, or was new in it.
type Counts struct {
	Games   int `json:"games"`
	Reviews int `json:"reviews"`
	Puzzles int `json:"puzzles"` // positions with practice progress
	Chats   int `json:"chats"`
}

type Manifest struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	ExportedAt int64  `json:"exportedAt"`
	Username   string `json:"username"`
	Counts     Counts `json:"counts"`
	// Skipped is how many games were left out because something is wrong with
	// them, so that they do not make the rest impossible to import.
	Skipped int `json:"skipped"`
}

// progress is what does not belong to one finished game.
type progress struct {
	Settings     map[string]string `json:"settings"`
	PracticeDays map[string]int    `json:"practiceDays"`
	Notation     map[string]int    `json:"notation"`
	Match        *matchRecord      `json:"match"` // the one being played, if any
}

type gameRecord struct {
	URL           string        `json:"url"`
	EndTime       int64         `json:"endTime"`
	Rated         bool          `json:"rated"`
	TimeClass     string        `json:"timeClass"`
	TimeControl   string        `json:"timeControl"`
	White         string        `json:"white"`
	WhiteRating   int           `json:"whiteRating"`
	Black         string        `json:"black"`
	BlackRating   int           `json:"blackRating"`
	Outcome       string        `json:"outcome"`
	Reason        string        `json:"reason"`
	ChessComWhite *float64      `json:"chesscomWhite"`
	ChessComBlack *float64      `json:"chesscomBlack"`
	Opening       string        `json:"opening"`
	PGN           string        `json:"pgn"`
	Review        *reviewRecord `json:"review,omitempty"`
	Match         *matchRecord  `json:"match,omitempty"` // for a game against the computer
	Practice      []practised   `json:"practice,omitempty"`
	Chat          []chatRecord  `json:"chat,omitempty"`
}

type reviewRecord struct {
	CreatedAt int64          `json:"createdAt"` // nanoseconds
	Body      *review.Review `json:"body"`
}

type matchRecord struct {
	StartedAt int64      `json:"startedAt"`
	White     bool       `json:"white"`
	Level     int        `json:"level"`
	Warnings  int        `json:"warnings"`
	Moves     []string   `json:"moves"`
	Tries     []play.Try `json:"tries"`
	Outcome   string     `json:"outcome"`
	Reason    string     `json:"reason"`
}

type practised struct {
	Ply      int   `json:"ply"`
	Streak   int   `json:"streak"`
	Attempts int   `json:"attempts"`
	DueAt    int64 `json:"dueAt"`
}

type chatRecord struct {
	Role string `json:"role"`
	Text string `json:"text"`
	Ply  int    `json:"ply"`
	At   int64  `json:"at"`
}

func (c *Counts) add(g *gameRecord) {
	c.Games++
	c.Puzzles += len(g.Practice)
	if g.Review != nil {
		c.Reviews++
	}
	if len(g.Chat) > 0 {
		c.Chats++
	}
}

// Export writes everything worth keeping to a zip file. The list of fetched
// months and the queue of reviews are left out: the app works those out again.
func (s *Store) Export(ctx context.Context, w io.Writer) (Manifest, error) {
	m := Manifest{Format: exportFormat, Version: exportVersion, ExportedAt: time.Now().Unix()}
	// One transaction, so that all of it is from the same moment.
	tx, err := s.reading(ctx)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()

	z := zip.NewWriter(w)
	p := progress{}
	if p.Settings, err = pairs[string](ctx, tx, `SELECT key, value FROM settings`); err != nil {
		return m, err
	}
	for key := range p.Settings {
		if !exported[key] {
			delete(p.Settings, key)
		}
	}
	if p.PracticeDays, err = pairs[int](ctx, tx, `SELECT day, answers FROM practice_days`); err != nil {
		return m, err
	}
	if p.Notation, err = pairs[int](ctx, tx, `SELECT item, owed FROM notation`); err != nil {
		return m, err
	}
	if p.Match, err = matchOf(ctx, tx, `outcome = '' ORDER BY id DESC LIMIT 1`); err != nil {
		return m, err
	}
	m.Username = p.Settings["username"]
	if err := addJSON(z, progressFile, p); err != nil {
		return m, err
	}

	f, err := z.Create(gamesFile)
	if err != nil {
		return m, err
	}
	out := bufio.NewWriter(f)
	enc := json.NewEncoder(out)
	ids, err := column(ctx, tx, `SELECT id FROM games ORDER BY end_time, id`)
	if err != nil {
		return m, err
	}
	for _, id := range ids {
		g, err := gameOf(ctx, tx, id)
		if err == nil {
			err = g.check(time.Now())
		}
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
		if err != nil {
			log.Printf("export: leaving out game %d: %v", id, err)
			m.Skipped++
			continue
		}
		if err := enc.Encode(g); err != nil {
			return m, err
		}
		m.Counts.add(g)
	}
	if err := out.Flush(); err != nil {
		return m, err
	}
	if err := addJSON(z, manifestFile, m); err != nil {
		return m, err
	}
	return m, z.Close()
}

// reading starts a transaction that does not keep others from writing.
func (s *Store) reading(ctx context.Context) (*sql.Tx, error) {
	return s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
}

func addJSON(z *zip.Writer, name string, v any) error {
	f, err := z.Create(name)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func gameOf(ctx context.Context, tx *sql.Tx, id int64) (*gameRecord, error) {
	g := &gameRecord{}
	var at sql.NullInt64
	var body sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT url, end_time, rated, time_class, time_control, white, white_rating, black, black_rating,
		outcome, reason, chesscom_white, chesscom_black, g.opening, pgn, r.created_at, r.body
		FROM games g LEFT JOIN reviews r ON r.game_id = g.id WHERE g.id = ?`, id).
		Scan(&g.URL, &g.EndTime, &g.Rated, &g.TimeClass, &g.TimeControl, &g.White, &g.WhiteRating, &g.Black, &g.BlackRating,
			&g.Outcome, &g.Reason, &g.ChessComWhite, &g.ChessComBlack, &g.Opening, &g.PGN, &at, &body)
	if err != nil {
		return nil, err
	}
	if body.Valid {
		g.Review = &reviewRecord{CreatedAt: at.Int64}
		if err := json.Unmarshal([]byte(body.String), &g.Review.Body); err != nil {
			return nil, err
		}
		g.Review.strip()
	}
	if g.Match, err = matchOf(ctx, tx, `game_id = ?`, id); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ply, streak, attempts, due_at FROM practice WHERE game_id = ? ORDER BY ply`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p practised
		if err := rows.Scan(&p.Ply, &p.Streak, &p.Attempts, &p.DueAt); err != nil {
			return nil, err
		}
		g.Practice = append(g.Practice, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	g.Chat, err = chatOf(ctx, tx, id)
	return g, err
}

// strip takes the explanations out. The app writes them anew whenever a review
// is shown, so they need not travel, and an import cannot bring its own.
func (r *reviewRecord) strip() {
	for i := range r.Body.Moves {
		r.Body.Moves[i].Explanation = review.Explanation{}
	}
}

func chatOf(ctx context.Context, tx *sql.Tx, game int64) ([]chatRecord, error) {
	rows, err := tx.QueryContext(ctx, `SELECT role, text, ply, at FROM chat WHERE game_id = ? ORDER BY id`, game)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []chatRecord
	for rows.Next() {
		var c chatRecord
		if err := rows.Scan(&c.Role, &c.Text, &c.Ply, &c.At); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// matchOf returns the match that fits the condition, or nil.
func matchOf(ctx context.Context, tx *sql.Tx, where string, args ...any) (*matchRecord, error) {
	m, err := scanMatch(tx.QueryRowContext(ctx, `SELECT `+matchColumns+` FROM matches WHERE `+where, args...).Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &matchRecord{m.StartedAt.Unix(), m.White, m.Level, m.Warnings, m.Moves, m.Tries, m.Outcome, m.Reason}, nil
}

func pairs[V any](ctx context.Context, tx *sql.Tx, query string) (map[string]V, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]V{}
	for rows.Next() {
		var k string
		var v V
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func column(ctx context.Context, tx *sql.Tx, query string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
