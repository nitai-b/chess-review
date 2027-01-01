package store

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/review"
)

// Whatever is in an export may have been changed by anyone, so all of it is
// held against what the app itself could have written.

const (
	maxPGN     = 64 << 10
	maxMessage = 64 << 10
	maxCount   = 1e6
)

var (
	username    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)
	computerURL = regexp.MustCompile(`^computer:[0-9]{1,18}$`)
	timeControl = regexp.MustCompile(`^[0-9+/]{0,30}$`)
	reasonWord  = regexp.MustCompile(`^[a-z0-9]{1,40}$`)
	lessonItem  = regexp.MustCompile(`^([a-h][1-8]|[A-Za-z]{1,12})$`)
	number      = regexp.MustCompile(`^[0-9]{1,4}$`)
	timeClasses = map[string]bool{"daily": true, "rapid": true, "blitz": true, "bullet": true, Computer: true}
	outcomes    = map[string]bool{"1-0": true, "0-1": true, "1/2-1/2": true}
)

// exported are the settings that go into an export.
var exported = map[string]bool{"username": true, "auto": true, "auto_per_hour": true, "auto_cores": true, "chat_with": true, "history": true}

func (p *progress) check(now time.Time) error {
	for key, v := range p.Settings {
		ok := false
		switch key {
		case "username":
			ok = username.MatchString(v)
		case "auto":
			ok = v == "on" || v == "off"
		case "auto_per_hour", "auto_cores":
			n, _ := strconv.Atoi(v)
			ok = number.MatchString(v) && n <= 1000 && (n > 0 || key == "auto_per_hour")
		case "history":
			n, _ := strconv.Atoi(v)
			ok = number.MatchString(v) && n <= MaxHistory
		case "chat_with":
			ok = v == "claude" || v == "codex"
		}
		if !ok {
			return fmt.Errorf("bad setting %.40q", key)
		}
	}
	for day, n := range p.PracticeDays {
		if _, err := time.Parse(time.DateOnly, day); err != nil || n < 1 || n > maxCount {
			return fmt.Errorf("bad practice day %.40q", day)
		}
	}
	for item, n := range p.Notation {
		if !lessonItem.MatchString(item) || n < 1 || n > maxOwed {
			return fmt.Errorf("bad notation item %.40q", item)
		}
	}
	if p.Match != nil {
		if p.Match.Outcome != "" {
			return errors.New("the game being played is over")
		}
		return p.Match.check(now)
	}
	return nil
}

func (g *gameRecord) check(now time.Time) error {
	computer := g.TimeClass == Computer
	if computer != (g.Match != nil) {
		return errors.New("a game against the computer is incomplete")
	}
	if computer && !computerURL.MatchString(g.URL) || !computer && !chessComURL(g.URL) {
		return errors.New("bad link")
	}
	for _, c := range []struct {
		what string
		ok   bool
	}{
		{"end time", past(g.EndTime, now)},
		{"time class", timeClasses[g.TimeClass]},
		{"time control", timeControl.MatchString(g.TimeControl)},
		{"player", playerName(g.White) && playerName(g.Black)},
		{"rating", g.WhiteRating >= 0 && g.WhiteRating <= 5000 && g.BlackRating >= 0 && g.BlackRating <= 5000},
		{"outcome", outcomes[g.Outcome]},
		{"reason", reasonWord.MatchString(g.Reason)},
		{"accuracy", percentage(g.ChessComWhite) && percentage(g.ChessComBlack)},
		{"opening", review.Plain(g.Opening, 300)},
		{"PGN", len(g.PGN) <= maxPGN && text(g.PGN)},
	} {
		if !c.ok {
			return errors.New("bad " + c.what)
		}
	}
	parsed, err := review.Parse(g.PGN)
	if errors.Is(err, review.ErrNoMoves) {
		parsed, err = &review.Game{}, nil
	}
	if err != nil {
		return err
	}
	if g.Match != nil {
		m := g.Match
		if m.Outcome != g.Outcome || m.Reason != g.Reason || strings.Join(m.Moves, " ") != strings.Join(parsed.UCI, " ") {
			return errors.New("the moves against the computer do not fit the game")
		}
		if err := m.check(now); err != nil {
			return err
		}
	}
	if g.Review != nil {
		if g.Review.Body == nil || g.Review.CreatedAt <= 0 || g.Review.CreatedAt > now.Add(24*time.Hour).UnixNano() {
			return errors.New("bad review")
		}
		if err := parsed.Check(g.Review.Body); err != nil {
			return err
		}
	}
	return g.checkNotes(len(parsed.Moves), now)
}

// checkNotes looks at what the player did with a game of that many plies.
func (g *gameRecord) checkNotes(plies int, now time.Time) error {
	seen := map[int]bool{}
	for _, p := range g.Practice {
		if p.Ply < 1 || p.Ply > plies || seen[p.Ply] || p.Attempts < 1 || p.Attempts > maxCount || p.Streak < 0 || p.Streak > p.Attempts ||
			!past(p.DueAt, now.AddDate(1, 0, 0)) {
			return errors.New("bad practice progress")
		}
		seen[p.Ply] = true
	}
	for _, c := range g.Chat {
		if c.Role != "player" && c.Role != "coach" || c.Text == "" || len(c.Text) > maxMessage || !text(c.Text) || c.Ply < 0 || c.Ply > plies || !past(c.At, now) {
			return errors.New("bad chat message")
		}
	}
	return nil
}

func (m *matchRecord) check(now time.Time) error {
	if !past(m.StartedAt, now) || m.Level < 0 || m.Level >= len(play.Levels) || m.Warnings < play.Unlimited || m.Warnings > 100 {
		return errors.New("bad settings of a game against the computer")
	}
	if len(m.Moves) > 2000 || len(m.Tries) > 2000 {
		return errors.New("a game against the computer is too long")
	}
	g, err := (&play.Match{Moves: m.Moves}).Replay()
	if err != nil {
		return err
	}
	if m.Outcome == "" {
		if over, _ := play.End(g); over != "" || m.Reason != "" {
			return errors.New("the game being played is over")
		}
	}
	positions := g.Positions()
	for _, t := range m.Tries {
		if t.Ply < 1 || t.Ply > len(positions) || t.Loss < 0 || t.Loss > 1 || !t.Cause.Known() {
			return errors.New("bad blunder in a game against the computer")
		}
		before := positions[t.Ply-1]
		mv, err := chess.AlgebraicNotation{}.Decode(before, t.SAN)
		if err != nil || (chess.UCINotation{}).Encode(before, mv) != t.UCI {
			return errors.New("illegal blunder in a game against the computer")
		}
		after := before.Update(mv)
		if after.String() != t.FEN {
			return errors.New("a blunder does not lead to its position")
		}
		if err := review.CheckLine(after, t.Reply); err != nil {
			return err
		}
	}
	return nil
}

// chessComURL matters because the app links to it.
func chessComURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && len(s) <= 300 && u.Scheme == "https" && (u.Host == "www.chess.com" || u.Host == "chess.com") && u.User == nil && review.Plain(s, 300)
}

func playerName(s string) bool { return s != "" && review.Plain(s, 60) }

// past allows for a clock that is a bit off.
func past(unix int64, now time.Time) bool {
	return unix > 0 && unix <= now.Add(24*time.Hour).Unix()
}

func percentage(v *float64) bool { return v == nil || *v >= 0 && *v <= 100 }

func text(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }
