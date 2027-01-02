// Package store keeps games and reviews in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/practice"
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
	created_at INTEGER NOT NULL, -- nanoseconds, so every new review differs
	white_accuracy REAL NOT NULL,
	black_accuracy REAL NOT NULL,
	opening TEXT NOT NULL,
	body TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS queue (
	game_id INTEGER PRIMARY KEY REFERENCES games (id),
	nodes INTEGER NOT NULL,
	added_at INTEGER NOT NULL -- nanoseconds
);
CREATE TABLE IF NOT EXISTS practice (
	game_id INTEGER NOT NULL REFERENCES games (id),
	ply INTEGER NOT NULL,
	streak INTEGER NOT NULL,
	attempts INTEGER NOT NULL,
	due_at INTEGER NOT NULL,
	PRIMARY KEY (game_id, ply)
);
CREATE TABLE IF NOT EXISTS practice_days (
	day TEXT PRIMARY KEY, -- local date
	answers INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS notation ( -- what to ask more often in the notation lessons
	item TEXT PRIMARY KEY, -- a square or a kind of move
	owed INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS chat (
	id INTEGER PRIMARY KEY,
	game_id INTEGER NOT NULL REFERENCES games (id),
	role TEXT NOT NULL, -- player or coach
	text TEXT NOT NULL,
	ply INTEGER NOT NULL, -- the position on the board
	at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_game ON chat (game_id);
CREATE TABLE IF NOT EXISTS matches ( -- games against the computer
	id INTEGER PRIMARY KEY,
	started_at INTEGER NOT NULL,
	white INTEGER NOT NULL, -- whether the player has White
	level INTEGER NOT NULL,
	warnings INTEGER NOT NULL,
	moves TEXT NOT NULL, -- UCI
	tries TEXT NOT NULL,
	outcome TEXT NOT NULL,
	reason TEXT NOT NULL,
	game_id INTEGER REFERENCES games (id) -- set when it is over
);`

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)&_txlock=immediate")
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

// setting returns a stored setting, or "" if it was never set.
func (s *Store) setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) set(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) Username(ctx context.Context) (string, error) { return s.setting(ctx, "username") }

func (s *Store) SetUsername(ctx context.Context, u string) error { return s.set(ctx, "username", u) }

// ChatWith is the coach that was asked last, or "".
func (s *Store) ChatWith(ctx context.Context) (string, error) { return s.setting(ctx, "chat_with") }

func (s *Store) SetChatWith(ctx context.Context, id string) error { return s.set(ctx, "chat_with", id) }

// Auto says how games are reviewed without being asked for. The limits start
// out low, so that a long backlog goes unnoticed.
type Auto struct {
	On      bool `json:"on"`
	PerHour int  `json:"perHour"` // older games to start in an hour, 0 for no limit
	Cores   int  `json:"cores"`   // engines to run in parallel
}

func (s *Store) Auto(ctx context.Context) (Auto, error) {
	a := Auto{On: true, PerHour: 10, Cores: 1}
	v, err := s.setting(ctx, "auto")
	if err != nil {
		return a, err
	}
	a.On = v != "off"
	for key, n := range map[string]*int{"auto_per_hour": &a.PerHour, "auto_cores": &a.Cores} {
		v, err := s.setting(ctx, key)
		if err != nil {
			return a, err
		}
		if i, err := strconv.Atoi(v); err == nil {
			*n = i
		}
	}
	return a, nil
}

func (s *Store) SetAuto(ctx context.Context, a Auto) error {
	v := "off"
	if a.On {
		v = "on"
	}
	return errors.Join(s.set(ctx, "auto", v),
		s.set(ctx, "auto_per_hour", strconv.Itoa(a.PerHour)), s.set(ctx, "auto_cores", strconv.Itoa(a.Cores)))
}

// Queued is a review someone asked for that is not finished yet.
type Queued struct {
	GameID int64
	Nodes  int
}

func (s *Store) Queue(ctx context.Context) ([]Queued, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT game_id, nodes FROM queue ORDER BY added_at, game_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Queued
	for rows.Next() {
		var q Queued
		if err := rows.Scan(&q.GameID, &q.Nodes); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Store) Enqueue(ctx context.Context, q Queued) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO queue VALUES (?, ?, ?)`, q.GameID, q.Nodes, time.Now().UnixNano())
	return err
}

func (s *Store) Dequeue(ctx context.Context, gameID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM queue WHERE game_id = ?`, gameID)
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
	ID          int64          `json:"id"`
	URL         string         `json:"url"`
	EndTime     int64          `json:"endTime"`
	Rated       bool           `json:"rated"`
	TimeClass   string         `json:"timeClass"`
	TimeControl string         `json:"timeControl"`
	White       Player         `json:"white"`
	Black       Player         `json:"black"`
	Outcome     string         `json:"outcome"`
	Reason      string         `json:"reason"`
	Opening     string         `json:"opening"`
	PGN         string         `json:"pgn,omitempty"` // only for a single game
	Review      *review.Review `json:"review,omitempty"`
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
	Online    bool   // leave out games against the computer
	Reviewed  string // yes or no
	Since     int64  // earliest end time, or 0
	Limit     int
	Offset    int
}

// from builds the FROM and WHERE clauses that select the filtered games.
func (f Filter) from() (string, []any) {
	where := []string{`(g.white = ? OR g.black = ?)`}
	args := []any{f.Username, f.Username}
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.TimeClass != "" {
		add(`g.time_class = ?`, f.TimeClass)
	}
	if f.Online {
		add(`g.time_class <> ?`, Computer)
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
	if f.Since > 0 {
		add(`g.end_time >= ?`, f.Since)
	}
	return ` FROM games g LEFT JOIN reviews r ON r.game_id = g.id WHERE ` + strings.Join(where, " AND "), args
}

func (s *Store) Games(ctx context.Context, f Filter) (games []Game, total int, err error) {
	from, args := f.from()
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
		g.Review = &review.Review{}
		err = json.Unmarshal([]byte(body.String), g.Review)
	}
	return g, err
}

// Result is the outline of a game from the filtered player's side.
type Result struct {
	ID          int64
	EndTime     int64
	TimeClass   string
	TimeControl string
	Rated       bool
	Rating      int // the player's, after the game
	White       bool
	Opponent    string
	Points      float64  // 1, 0.5 or 0
	Opening     string   // chess.com's name
	Computer    bool     // played here, against the computer
	Accuracy    *float64 // nil without a review
	ReviewedAt  int64
}

// Count is the number of games that match the filter.
func (s *Store) Count(ctx context.Context, f Filter) (n int, err error) {
	from, args := f.from()
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&n)
	return n, err
}

// Results returns every game that matches the filter, newest first. It leaves
// Limit and Offset aside.
func (s *Store) Results(ctx context.Context, f Filter) ([]Result, error) {
	from, args := f.from()
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.end_time, g.time_class, g.time_control, g.rated, g.white, g.white_rating, g.black, g.black_rating, g.outcome, g.opening,
		r.white_accuracy, r.black_accuracy, COALESCE(r.created_at, 0)`+from+` ORDER BY g.end_time DESC, g.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		var r Result
		var white, black, outcome string
		var whiteRating, blackRating int
		var whiteAcc, blackAcc *float64
		if err := rows.Scan(&r.ID, &r.EndTime, &r.TimeClass, &r.TimeControl, &r.Rated, &white, &whiteRating, &black, &blackRating, &outcome, &r.Opening, &whiteAcc, &blackAcc, &r.ReviewedAt); err != nil {
			return nil, err
		}
		r.Computer = r.TimeClass == Computer
		r.White = strings.EqualFold(white, f.Username)
		r.Opponent, r.Accuracy, r.Rating = white, blackAcc, blackRating
		if r.White {
			r.Opponent, r.Accuracy, r.Rating = black, whiteAcc, whiteRating
		}
		switch {
		case outcome == "1/2-1/2":
			r.Points = 0.5
		case (outcome == "1-0") == r.White:
			r.Points = 1
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Review loads one stored review.
func (s *Store) Review(ctx context.Context, id int64) (*review.Review, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM reviews WHERE game_id = ?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var r review.Review
	return &r, json.Unmarshal([]byte(body), &r)
}

// Practice returns the progress on every position that has been practised.
func (s *Store) Practice(ctx context.Context) (map[practice.Key]practice.Progress, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT game_id, ply, streak, attempts, due_at FROM practice`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[practice.Key]practice.Progress{}
	for rows.Next() {
		var k practice.Key
		var p practice.Progress
		var due int64
		if err := rows.Scan(&k.GameID, &k.Ply, &p.Streak, &p.Attempts, &due); err != nil {
			return nil, err
		}
		p.Due = time.Unix(due, 0)
		out[k] = p
	}
	return out, rows.Err()
}

// SavePractice stores the progress on a position and counts it towards the day.
func (s *Store) SavePractice(ctx context.Context, k practice.Key, p practice.Progress, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO practice VALUES (?,?,?,?,?)`, k.GameID, k.Ply, p.Streak, p.Attempts, p.Due.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO practice_days VALUES (?, 1)
		ON CONFLICT (day) DO UPDATE SET answers = answers + 1`, now.Format(time.DateOnly)); err != nil {
		return err
	}
	return tx.Commit()
}

// PracticeDays tells how much was practised today and for how many days running.
func (s *Store) PracticeDays(ctx context.Context, now time.Time) (practice.Today, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT day, answers FROM practice_days`)
	if err != nil {
		return practice.Today{}, err
	}
	defer rows.Close()
	days := map[string]int{}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			return practice.Today{}, err
		}
		days[d] = n
	}
	return practice.CountDays(days, now), rows.Err()
}

func (s *Store) SaveReview(ctx context.Context, id int64, r *review.Review) error {
	return saveReview(ctx, s.db, id, time.Now().UnixNano(), r)
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func saveReview(ctx context.Context, db execer, id, at int64, r *review.Review) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	opening := ""
	if r.Opening != nil {
		opening = r.Opening.Name
	}
	_, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO reviews VALUES (?,?,?,?,?,?)`,
		id, at, r.White.Accuracy, r.Black.Accuracy, opening, string(body))
	return err
}

// Message is one side of a conversation about a game.
type Message struct {
	Role string `json:"role"` // player or coach
	Text string `json:"text"`
	Ply  int    `json:"ply"`
}

func (s *Store) Chat(ctx context.Context, gameID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT role, text, ply FROM chat WHERE game_id = ? ORDER BY id`, gameID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.Role, &m.Text, &m.Ply); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddChat stores a question together with its answer.
func (s *Store) AddChat(ctx context.Context, gameID int64, ply int, question, answer string) error {
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO chat (game_id, role, text, ply, at) VALUES (?, 'player', ?, ?, ?), (?, 'coach', ?, ?, ?)`,
		gameID, question, ply, now, gameID, answer, ply, now)
	return err
}

func (s *Store) ClearChat(ctx context.Context, gameID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat WHERE game_id = ?`, gameID)
	return err
}

// ChatCount is how many games have a conversation.
func (s *Store) ChatCount(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT game_id) FROM chat`).Scan(&n)
	return n, err
}

func (s *Store) ClearChats(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat`)
	return err
}
