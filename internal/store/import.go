package store

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nitai-b/chess-review/internal/play"
)

// MaxImport is the largest file that is accepted.
const MaxImport = 256 << 20

// A small zip file can unpack to a huge one, so what comes out is limited too.
const (
	maxUnpacked = 4 << 30
	maxLine     = 16 << 20 // one game with everything about it
	maxSmall    = 4 << 20  // each of the other two files
)

// ErrImport is wrapped by every error that is about the file, as opposed to
// this app.
var ErrImport = errors.New("this file cannot be imported")

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %w", ErrImport, fmt.Errorf(format, a...))
}

// Import is an export that passed every check.
type Import struct {
	Manifest
	progress progress
	games    *zip.File
}

// Report tells what an import changed, or would change.
type Report struct {
	Manifest
	Added Counts `json:"added"`
}

// ReadImport checks a whole export without touching the database.
func ReadImport(ctx context.Context, r io.ReaderAt, size int64) (*Import, error) {
	if size > MaxImport {
		return nil, bad("it is larger than %d MB", MaxImport>>20)
	}
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, bad("it is not a complete zip file")
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		if f.Name != manifestFile && f.Name != progressFile && f.Name != gamesFile || files[f.Name] != nil {
			return nil, bad("it has something in it that is not from chess-review: %.60q", f.Name)
		}
		files[f.Name] = f
	}
	if len(files) != 3 {
		return nil, bad("it was not exported by chess-review, or a part is missing")
	}
	in := &Import{games: files[gamesFile]}
	// A newer version may have fields that are unknown here, so its version is
	// looked at before anything else.
	raw, err := small(files[manifestFile])
	if err != nil {
		return nil, err
	}
	var v struct {
		Format  string
		Version int
	}
	if json.Unmarshal(raw, &v) != nil || v.Format != exportFormat {
		return nil, bad("it was not exported by chess-review")
	}
	if v.Version != exportVersion {
		return nil, bad("it is version %d of the format and this app reads version %d; update the app first", v.Version, exportVersion)
	}
	if err := strict(raw, &in.Manifest); err != nil {
		return nil, bad("%s: %w", manifestFile, err)
	}
	if raw, err = small(files[progressFile]); err != nil {
		return nil, err
	}
	if err := strict(raw, &in.progress); err != nil {
		return nil, bad("%s: %w", progressFile, err)
	}
	now := time.Now()
	if err := in.progress.check(now); err != nil {
		return nil, bad("%s: %w", progressFile, err)
	}
	if !past(in.ExportedAt, now) || in.Username != in.progress.Settings["username"] || in.Skipped < 0 {
		return nil, bad("%s does not fit the rest", manifestFile)
	}
	counts, err := in.checkGames(ctx, now)
	if err != nil {
		return nil, err
	}
	if counts != in.Counts {
		return nil, bad("it should have %d games and %d reviews, but has %d and %d", in.Counts.Games, in.Counts.Reviews, counts.Games, counts.Reviews)
	}
	return in, nil
}

// checkGames replays every game, a few at a time since that takes a while.
func (in *Import) checkGames(ctx context.Context, now time.Time) (Counts, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	type job struct {
		line int
		raw  []byte
	}
	var mu sync.Mutex
	var counts Counts
	seen := map[string]bool{}
	jobs := make(chan job)
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()/2) {
		wg.Go(func() {
			for j := range jobs {
				if ctx.Err() != nil {
					continue
				}
				g, err := checkLine(j.raw, now)
				if err != nil {
					cancel(bad("%s line %d: %w", gamesFile, j.line, err))
					continue
				}
				mu.Lock()
				if seen[g.identity()] {
					cancel(bad("%s line %d: this game is in it twice", gamesFile, j.line))
				}
				seen[g.identity()] = true
				counts.add(g)
				mu.Unlock()
			}
		})
	}
	n := 0
	err := in.lines(func(raw []byte) error {
		n++
		select {
		case jobs <- job{n, bytes.Clone(raw)}:
			return nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	})
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		return counts, context.Cause(ctx)
	}
	return counts, err
}

func checkLine(raw []byte, now time.Time) (g *gameRecord, err error) {
	// The chess library was not written with hostile input in mind.
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("the game cannot be read")
		}
	}()
	g = &gameRecord{}
	if err := strict(raw, g); err != nil {
		return nil, err
	}
	return g, g.check(now)
}

// identity is what makes a game the same one in another database. The number
// in the link of a game against the computer only counts in its own.
func (g *gameRecord) identity() string {
	if g.Match != nil {
		return fmt.Sprintf("computer %d", g.Match.StartedAt)
	}
	return g.URL
}

// lines calls f with every game. Reading to the end also makes the zip reader
// compare the checksum.
func (in *Import) lines(f func([]byte) error) error {
	r, err := in.games.Open()
	if err != nil {
		return bad("%s: %w", gamesFile, err)
	}
	defer r.Close()
	left := &io.LimitedReader{R: r, N: maxUnpacked}
	sc := bufio.NewScanner(left)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		if err := f(sc.Bytes()); err != nil {
			return err
		}
	}
	if sc.Err() != nil {
		return bad("%s is damaged: %w", gamesFile, sc.Err())
	}
	if left.N <= 0 {
		return bad("it is too large once unpacked")
	}
	return nil
}

func small(f *zip.File) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, bad("%s: %w", f.Name, err)
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, maxSmall+1))
	if err != nil {
		return nil, bad("%s is damaged: %w", f.Name, err)
	}
	if len(raw) > maxSmall {
		return nil, bad("%s is too large", f.Name)
	}
	return raw, nil
}

// strict decodes exactly one value without unknown fields.
func strict(raw []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("something follows after the data")
	}
	return nil
}

// Import adds what is missing here and never removes anything. Where both have
// something, the one that got further is kept. With dry it only finds out what
// would change. Either all of it is saved or nothing.
func (s *Store) Import(ctx context.Context, in *Import, dry bool) (Report, error) {
	rep := Report{Manifest: in.Manifest}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return rep, err
	}
	defer tx.Rollback()

	var mine string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'username'`).Scan(&mine); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rep, err
	}
	if mine != "" && in.Username != "" && !strings.EqualFold(mine, in.Username) {
		return rep, bad("it belongs to %s, and this app is set to %s", in.Username, mine)
	}
	for key, v := range in.progress.Settings {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings VALUES (?, ?)`, key, v); err != nil {
			return rep, err
		}
	}
	for day, n := range in.progress.PracticeDays {
		if _, err := tx.ExecContext(ctx, `INSERT INTO practice_days VALUES (?, ?) ON CONFLICT (day) DO UPDATE SET answers = max(answers, excluded.answers)`, day, n); err != nil {
			return rep, err
		}
	}
	for item, n := range in.progress.Notation {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO notation VALUES (?, ?)`, item, n); err != nil {
			return rep, err
		}
	}
	err = in.lines(func(raw []byte) error {
		g := &gameRecord{}
		if err := strict(raw, g); err != nil {
			return err
		}
		return g.save(ctx, tx, &rep.Added)
	})
	if err != nil {
		return rep, err
	}
	if m := in.progress.Match; m != nil {
		if _, err := m.save(ctx, tx); err != nil {
			return rep, err
		}
	}
	if dry {
		return rep, nil
	}
	return rep, tx.Commit()
}

func (g *gameRecord) save(ctx context.Context, tx *sql.Tx, added *Counts) error {
	url, match := g.URL, int64(0)
	if g.Match != nil {
		id, err := g.Match.save(ctx, tx)
		if err != nil || id == 0 {
			return err
		}
		match, url = id, fmt.Sprintf("computer:%d", id)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO games
		(url, end_time, rated, time_class, time_control, white, white_rating, black, black_rating, outcome, reason, chesscom_white, chesscom_black, opening, pgn)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT (url) DO NOTHING`,
		url, g.EndTime, g.Rated, g.TimeClass, g.TimeControl, g.White, g.WhiteRating, g.Black, g.BlackRating,
		g.Outcome, g.Reason, g.ChessComWhite, g.ChessComBlack, g.Opening, g.PGN)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		added.Games++
	}
	var id int64
	var pgn string
	if err := tx.QueryRowContext(ctx, `SELECT id, pgn FROM games WHERE url = ?`, url).Scan(&id, &pgn); err != nil {
		return err
	}
	if pgn != g.PGN {
		return nil // what the file says about it was only checked against its own moves
	}
	if match != 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE matches SET game_id = ? WHERE id = ?`, id, match); err != nil {
			return err
		}
	}
	if g.Review != nil {
		var newer bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reviews WHERE game_id = ? AND created_at >= ?)`, id, g.Review.CreatedAt).Scan(&newer); err != nil {
			return err
		}
		if !newer {
			g.Review.strip()
			if err := saveReview(ctx, tx, id, g.Review.CreatedAt, g.Review.Body); err != nil {
				return err
			}
			added.Reviews++
		}
	}
	for _, p := range g.Practice {
		res, err := tx.ExecContext(ctx, `INSERT INTO practice VALUES (?,?,?,?,?) ON CONFLICT (game_id, ply) DO UPDATE
			SET streak = excluded.streak, attempts = excluded.attempts, due_at = excluded.due_at WHERE excluded.attempts > attempts`,
			id, p.Ply, p.Streak, p.Attempts, p.DueAt)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		added.Puzzles += int(n)
	}
	return g.saveChat(ctx, tx, id, added)
}

// saveChat adds the messages that follow on the ones here. A chat that went
// another way here is left alone.
func (g *gameRecord) saveChat(ctx context.Context, tx *sql.Tx, id int64, added *Counts) error {
	have, err := chatOf(ctx, tx, id)
	if err != nil || len(have) >= len(g.Chat) {
		return err
	}
	for i, c := range have {
		if c != g.Chat[i] {
			return nil
		}
	}
	for _, c := range g.Chat[len(have):] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat (game_id, role, text, ply, at) VALUES (?,?,?,?,?)`, id, c.Role, c.Text, c.Ply, c.At); err != nil {
			return err
		}
	}
	added.Chats++
	return nil
}

// save returns the match's id here, or 0 if it was left out: the one here went
// on differently or got further, or another is going and only one can be.
func (m *matchRecord) save(ctx context.Context, tx *sql.Tx) (id int64, err error) {
	var outcome, moves string
	err = tx.QueryRowContext(ctx, `SELECT id, outcome, moves FROM matches WHERE started_at = ?`, m.StartedAt).Scan(&id, &outcome, &moves)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	theirs := strings.Join(m.Moves, " ")
	if err == nil && (outcome != "" || !strings.HasPrefix(theirs, moves) || m.Outcome == "" && len(theirs) <= len(moves)) {
		if outcome != m.Outcome || moves != theirs {
			return 0, nil
		}
		return id, nil
	}
	if err != nil {
		if m.Outcome == "" {
			var going bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM matches WHERE outcome = '')`).Scan(&going); err != nil || going {
				return 0, err
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO matches (started_at, white, level, warnings, moves, tries, outcome, reason) VALUES (?, 0, 0, 0, '', '[]', '', '')`, m.StartedAt)
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	}
	if m.Tries == nil {
		m.Tries = []play.Try{}
	}
	tries, err := json.Marshal(m.Tries)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE matches SET white = ?, level = ?, warnings = ?, moves = ?, tries = ?, outcome = ?, reason = ? WHERE id = ?`,
		m.White, m.Level, m.Warnings, theirs, string(tries), m.Outcome, m.Reason, id)
	return id, err
}
