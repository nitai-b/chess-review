// Package store keeps games and reviews in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/review"
)

const schema = `
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS months (
	username TEXT NOT NULL, month TEXT NOT NULL, fetched_at INTEGER NOT NULL,
	PRIMARY KEY (username, month)
);
CREATE TABLE IF NOT EXISTS games (
	id INTEGER PRIMARY KEY,
	url TEXT NOT NULL UNIQUE,
	end_time INTEGER NOT NULL,
	rated INTEGER NOT NULL,
	time_class TEXT NOT NULL,
	time_control TEXT NOT NULL,
	white TEXT NOT NULL COLLATE NOCASE,
	white_rating INTEGER NOT NULL,
	black TEXT NOT NULL COLLATE NOCASE,
	black_rating INTEGER NOT NULL,
	outcome TEXT NOT NULL,
	reason TEXT NOT NULL,
	chesscom_white REAL,
	chesscom_black REAL,
	opening TEXT NOT NULL,
	pgn TEXT NOT NULL -- last, so lists can skip over it
);
CREATE INDEX IF NOT EXISTS games_white ON games (white, end_time);
CREATE INDEX IF NOT EXISTS games_black ON games (black, end_time);
CREATE TABLE IF NOT EXISTS reviews (
	game_id INTEGER PRIMARY KEY REFERENCES games (id),
	created_at INTEGER NOT NULL,
	white_accuracy REAL NOT NULL,
	black_accuracy REAL NOT NULL,
	opening TEXT NOT NULL,
	body TEXT NOT NULL
);`

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Username(ctx context.Context) (string, error) {
	var u string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'username'`).Scan(&u)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return u, err
}

func (s *Store) SetUsername(ctx context.Context, u string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings VALUES ('username', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, u)
	return err
}

// FetchedMonths tells when each of a player's months was last downloaded.
func (s *Store) FetchedMonths(ctx context.Context, username string) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT month, fetched_at FROM months WHERE username = ?`, username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var m string
		var at int64
		if err := rows.Scan(&m, &at); err != nil {
			return nil, err
		}
		out[m] = time.Unix(at, 0)
	}
	return out, rows.Err()
}

// SaveMonth stores a month's games and returns how many were new. Variants
// such as Chess960 are left out because the review only knows standard chess.
func (s *Store) SaveMonth(ctx context.Context, username, month string, at time.Time, games []chesscom.Game) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for _, g := range games {
		if g.Rules != "chess" || g.PGN == "" {
			continue
		}
		var white, black any
		if g.Accuracies != nil {
			white, black = g.Accuracies.White, g.Accuracies.Black
		}
		reason := g.White.Result
		if reason == "win" {
			reason = g.Black.Result
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM games WHERE url = ?)`, g.URL).Scan(&exists); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO games
			(url, end_time, rated, time_class, time_control, white, white_rating, black, black_rating, outcome, reason, chesscom_white, chesscom_black, opening, pgn)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (url) DO UPDATE SET chesscom_white = excluded.chesscom_white, chesscom_black = excluded.chesscom_black`,
			g.URL, g.EndTime, g.Rated, g.TimeClass, g.TimeControl, g.White.Username, g.White.Rating,
			g.Black.Username, g.Black.Rating, g.Outcome(), reason, white, black, openingFromPGN(g.PGN), g.PGN); err != nil {
			return 0, err
		}
		if !exists {
			added++
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO months VALUES (?,?,?)
		ON CONFLICT (username, month) DO UPDATE SET fetched_at = excluded.fetched_at`, username, month, at.Unix()); err != nil {
		return 0, err
	}
	return added, tx.Commit()
}

type Player struct {
	Name     string   `json:"name"`
	Rating   int      `json:"rating"`
	Accuracy *float64 `json:"accuracy"` // from our review
	ChessCom *float64 `json:"chesscom"` // from chess.com's review, if it had one
}

type Game struct {
	ID          int64           `json:"id"`
	URL         string          `json:"url"`
	EndTime     int64           `json:"endTime"`
	Rated       bool            `json:"rated"`
	TimeClass   string          `json:"timeClass"`
	TimeControl string          `json:"timeControl"`
	White       Player          `json:"white"`
	Black       Player          `json:"black"`
	Outcome     string          `json:"outcome"`
	Reason      string          `json:"reason"`
	Opening     string          `json:"opening"`
	PGN         string          `json:"pgn,omitempty"` // only for a single game
	Review      json.RawMessage `json:"review,omitempty"`
}

const gameColumns = `g.id, g.url, g.end_time, g.rated, g.time_class, g.time_control, g.white, g.white_rating,
	r.white_accuracy, g.chesscom_white, g.black, g.black_rating, r.black_accuracy, g.chesscom_black, g.outcome, g.reason,
	COALESCE(NULLIF(r.opening, ''), g.opening)`

func scanGame(scan func(...any) error, extra ...any) (Game, error) {
	var g Game
	err := scan(append([]any{&g.ID, &g.URL, &g.EndTime, &g.Rated, &g.TimeClass, &g.TimeControl, &g.White.Name, &g.White.Rating,
		&g.White.Accuracy, &g.White.ChessCom, &g.Black.Name, &g.Black.Rating, &g.Black.Accuracy, &g.Black.ChessCom, &g.Outcome, &g.Reason,
		&g.Opening}, extra...)...)
	return g, err
}

// openingFromPGN reads the name out of chess.com's opening link, for games
// that have no review yet.
func openingFromPGN(pgn string) string {
	_, rest, ok := strings.Cut(pgn, `[ECOUrl "https://www.chess.com/openings/`)
	if !ok {
		return ""
	}
	slug, _, _ := strings.Cut(rest, `"`)
	// The slug ends in move notation: "Pirc-Defense-Main-Line-6...Na6-7.O-O".
	if i := strings.IndexAny(slug, ".0123456789"); i >= 0 {
		slug = slug[:i]
	}
	slug = strings.TrimSuffix(strings.TrimRight(slug, "-"), "-with")
	return strings.ReplaceAll(slug, "-", " ")
}

type Filter struct {
	Username  string
	TimeClass string
	Result    string // win, loss or draw
	Color     string // white or black
	Opponent  string
	Reviewed  string // yes or no
	Limit     int
	Offset    int
}

func (s *Store) Games(ctx context.Context, f Filter) (games []Game, total int, err error) {
	where := []string{`(g.white = ? OR g.black = ?)`}
	args := []any{f.Username, f.Username}
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.TimeClass != "" {
		add(`g.time_class = ?`, f.TimeClass)
	}
	switch f.Result {
	case "draw":
		add(`g.outcome = '1/2-1/2'`)
	case "win":
		add(`g.outcome = CASE WHEN g.white = ? THEN '1-0' ELSE '0-1' END`, f.Username)
	case "loss":
		add(`g.outcome = CASE WHEN g.white = ? THEN '0-1' ELSE '1-0' END`, f.Username)
	}
	switch f.Color {
	case "white":
		add(`g.white = ?`, f.Username)
	case "black":
		add(`g.black = ?`, f.Username)
	}
	if f.Opponent != "" {
		add(`instr(lower(CASE WHEN g.white = ? THEN g.black ELSE g.white END), lower(?)) > 0`, f.Username, f.Opponent)
	}
	switch f.Reviewed {
	case "yes":
		add(`r.game_id IS NOT NULL`)
	case "no":
		add(`r.game_id IS NULL`)
	}
	from := ` FROM games g LEFT JOIN reviews r ON r.game_id = g.id WHERE ` + strings.Join(where, " AND ")
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+gameColumns+from+` ORDER BY g.end_time DESC, g.id DESC LIMIT ? OFFSET ?`,
		append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	games = []Game{}
	for rows.Next() {
		g, err := scanGame(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		games = append(games, g)
	}
	return games, total, rows.Err()
}

// Game returns one game with its review, if it has one.
func (s *Store) Game(ctx context.Context, id int64) (Game, error) {
	var pgn string
	var body sql.NullString
	row := s.db.QueryRowContext(ctx, `SELECT `+gameColumns+`, g.pgn, r.body FROM games g LEFT JOIN reviews r ON r.game_id = g.id WHERE g.id = ?`, id)
	g, err := scanGame(row.Scan, &pgn, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	g.PGN = pgn
	if body.Valid {
		g.Review = json.RawMessage(body.String)
	}
	return g, err
}

func (s *Store) SaveReview(ctx context.Context, id int64, r *review.Review) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	opening := ""
	if r.Opening != nil {
		opening = r.Opening.Name
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO reviews VALUES (?,?,?,?,?,?)`,
		id, time.Now().Unix(), r.White.Accuracy, r.Black.Accuracy, opening, string(body))
	return err
}
