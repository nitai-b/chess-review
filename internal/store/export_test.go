package store

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/play"
	"github.com/nitai-b/chess-review/internal/practice"
	"github.com/nitai-b/chess-review/internal/review"
)

func empty(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const link = "https://www.chess.com/game/live/1"

// filled has one of everything.
func filled(t *testing.T) *Store {
	t.Helper()
	ctx, s, now := context.Background(), empty(t), time.Now()
	must(t, s.SetUsername(ctx, "Me"))
	must(t, s.SetHistory(ctx, 6))
	_, err := s.SaveMonth(ctx, "Me", "2026/11", now, []chesscom.Game{
		{URL: link, PGN: "[TimeControl \"600\"]\n\n1. e4 {[%clk 0:09:58]} 1... e5 {[%clk 0:09:55]} 1-0", EndTime: 1000, Rules: "chess", TimeClass: "rapid", TimeControl: "600",
			White: chesscom.Side{Username: "Me", Rating: 500, Result: "win"}, Black: chesscom.Side{Username: "Ann", Rating: 510, Result: "resigned"}},
		{URL: link + "2", PGN: "[Event \"x\"]\n\n1-0", EndTime: 1001, Rules: "chess", TimeClass: "daily", TimeControl: "1/86400", // nobody moved
			White: chesscom.Side{Username: "Me", Result: "win"}, Black: chesscom.Side{Username: "Ann", Result: "abandoned"}},
	})
	must(t, err)
	must(t, s.SaveReview(ctx, 1, sample(t, "1. e4 e5 1-0")))
	must(t, s.SavePractice(ctx, practice.Key{GameID: 1, Ply: 1}, practice.Progress{Streak: 1, Attempts: 2, Due: now}, now))
	must(t, s.SaveNotation(ctx, []string{"c6"}, false))
	must(t, s.AddChat(ctx, 1, 1, "Why <b>e4</b>?", "It takes the centre."))
	m := &play.Match{StartedAt: now.Add(-time.Hour), Level: 1, Warnings: 3, White: true}
	must(t, s.AddMatch(ctx, m))
	m.Moves = []string{"f2f3", "e7e5", "g2g4", "d8h4"}
	m.Outcome, m.Reason = "0-1", "checkmated"
	m.Tries = []play.Try{{Ply: 3, UCI: "g2g4", SAN: "g4", FEN: "rnbqkbnr/pppp1ppp/8/4p3/6P1/5P2/PPPPP2P/RNBQKBNR b KQkq g3 0 2", Loss: 0.5, Cause: review.AllowsMate,
		Reply: review.Line{Score: engine.Score{CP: -900}, Depth: 5, UCI: "d8h4", SAN: []string{"Qh4#"}}, Warned: true}}
	must(t, s.SaveMatch(ctx, m, "Me", now))
	going := &play.Match{StartedAt: now, Level: 2, White: true}
	must(t, s.AddMatch(ctx, going))
	going.Moves = []string{"d2d4"}
	must(t, s.SaveMatch(ctx, going, "Me", now))
	return s
}

// sample is a review as the app would have made it.
func sample(t *testing.T, pgn string) *review.Review {
	g, err := review.Parse(pgn)
	must(t, err)
	r := &review.Review{Engine: "Test", Nodes: 1, White: review.Side{Accuracy: 90, Counts: map[review.Class]int{"best": 1}}, Black: review.Side{Accuracy: 80, Counts: map[review.Class]int{}}}
	for _, p := range g.Positions {
		r.Positions = append(r.Positions, review.Position{FEN: p.String(), Win: 0.5, Lines: []review.Line{}})
	}
	for i := range g.Moves {
		r.Moves = append(r.Moves, review.Move{SAN: g.SAN[i], UCI: g.UCI[i], Color: []string{"white", "black"}[i%2], Number: i/2 + 1, Class: review.Best, Accuracy: 100})
	}
	r.Positions[0].Lines = []review.Line{{UCI: "e2e4", SAN: []string{"e4", "e5"}}}
	return r
}

func export(t *testing.T, s *Store) map[string]string {
	t.Helper()
	var b bytes.Buffer
	m, err := s.Export(context.Background(), &b)
	must(t, err)
	if m.Skipped != 0 {
		t.Fatalf("%d games skipped", m.Skipped)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	must(t, err)
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		must(t, err)
		raw, err := io.ReadAll(r)
		must(t, err)
		out[f.Name] = string(raw)
	}
	return out
}

func pack(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range files {
		f, _ := z.Create(name)
		io.WriteString(f, body)
	}
	z.Close()
	return b.Bytes()
}

func load(s *Store, raw []byte, dry bool) (Report, error) {
	in, err := ReadImport(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return Report{}, err
	}
	return s.Import(context.Background(), in, dry)
}

func TestExportAndImport(t *testing.T) {
	ctx := context.Background()
	from, to := filled(t), empty(t)
	files := export(t, from)
	all := Counts{Games: 3, Reviews: 1, Puzzles: 1, Chats: 1}

	rep, err := load(to, pack(files), true)
	must(t, err)
	if rep.Added != all || rep.Counts != all {
		t.Errorf("check: %+v", rep)
	}
	if u, _ := to.Username(ctx); u != "" {
		t.Error("a check changed something")
	}
	for _, want := range []Counts{all, {}} { // a second time adds nothing
		rep, err := load(to, pack(files), false)
		must(t, err)
		if rep.Added != want {
			t.Errorf("added %+v, want %+v", rep.Added, want)
		}
	}
	again := export(t, to)
	if again[progressFile] != files[progressFile] || again[gamesFile] != files[gamesFile] {
		t.Errorf("the copy differs:\n%s\n%s", files, again)
	}
	if last, _ := to.Matches(ctx, 1); len(last) != 1 || last[0].Outcome != "" {
		t.Errorf("the match in progress should come first: %+v", last)
	}
}

func TestImportKeepsWhatIsHere(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	s := filled(t)
	old := pack(export(t, s))
	must(t, s.AddChat(ctx, 1, 2, "And e5?", "The same."))
	must(t, s.SavePractice(ctx, practice.Key{GameID: 1, Ply: 1}, practice.Progress{Streak: 2, Attempts: 3, Due: now}, now))
	must(t, s.SaveReview(ctx, 1, sample(t, "1. e4 e5 1-0")))
	must(t, s.SetAuto(ctx, Auto{On: false, PerHour: 5, Cores: 2}))
	newer := export(t, s)
	rep, err := load(s, old, false)
	must(t, err)
	if after := export(t, s); rep.Added != (Counts{}) || after[gamesFile] != newer[gamesFile] || after[progressFile] != newer[progressFile] {
		t.Errorf("an old export changed something: %+v", rep.Added)
	}

	// The other way round, the older copy catches up.
	other := empty(t)
	_, err = load(other, old, false)
	must(t, err)
	rep, err = load(other, pack(newer), false)
	must(t, err)
	if want := (Counts{Reviews: 1, Puzzles: 1, Chats: 1}); rep.Added != want || !reflect.DeepEqual(export(t, other)[gamesFile], newer[gamesFile]) {
		t.Errorf("catching up: %+v", rep.Added)
	}

	// Games against the computer on two machines have the same numbers.
	third := empty(t)
	m := &play.Match{StartedAt: now.Add(-48 * time.Hour), Level: 0, White: false}
	must(t, third.SetUsername(ctx, "me"))
	must(t, third.AddMatch(ctx, m))
	m.Moves, m.Outcome, m.Reason = []string{"e2e4", "e7e5"}, "1-0", "resigned"
	must(t, third.SaveMatch(ctx, m, "me", now))
	rep, err = load(third, old, false)
	must(t, err)
	if n, _ := third.Count(ctx, Filter{Username: "me"}); n != 4 || rep.Added.Games != 3 {
		t.Errorf("%d games after adding %+v", n, rep.Added)
	}
}

func TestBadImports(t *testing.T) {
	s := filled(t)
	good := export(t, s)
	whole := pack(good)
	change := func(file, old, new string) []byte {
		t.Helper()
		if !strings.Contains(good[file], old) {
			t.Fatalf("%s has no %s", file, old)
		}
		files := map[string]string{}
		for k, v := range good {
			files[k] = v
		}
		files[file] = strings.Replace(files[file], old, new, 1)
		return pack(files)
	}
	games := func(old, new string) []byte { t.Helper(); return change(gamesFile, old, new) }
	flipped := bytes.Clone(whole)
	flipped[bytes.Index(flipped, []byte(gamesFile))+len(gamesFile)+40] ^= 0xff
	first, _, _ := strings.Cut(good[gamesFile], "\n")
	extra := map[string]string{"../../.bashrc": "x"}
	for k, v := range good {
		extra[k] = v
	}
	for name, raw := range map[string][]byte{
		"empty":                {},
		"not a zip":            []byte("hello"),
		"cut short":            whole[:len(whole)/2],
		"flipped byte":         flipped,
		"another file in it":   pack(extra),
		"file missing":         pack(map[string]string{manifestFile: good[manifestFile]}),
		"another format":       change(manifestFile, exportFormat, "other"),
		"newer version":        change(manifestFile, `"version": 1`, `"version": 2, "new": 1`),
		"wrong count":          change(manifestFile, `"games": 3`, `"games": 4`),
		"another username":     change(manifestFile, `"Me"`, `"You"`),
		"unknown setting":      change(progressFile, `"username"`, `"path"`),
		"bad username":         change(progressFile, `"Me"`, `"<script>"`),
		"bad day":              change(progressFile, time.Now().Format(time.DateOnly), "today"),
		"game being played":    change(progressFile, "d2d4", "d2d5"),
		"game twice":           games(first+"\n", first+"\n"+first+"\n"),
		"line cut short":       games(first, first[:len(first)-5]),
		"unknown field":        games(`"url"`, `"extra":1,"url"`),
		"script as link":       games(link, "javascript:alert(1)"),
		"another site":         games("www.chess.com", "www.chess.com.evil.example"),
		"signed-in link":       games("www.chess.com", "x@www.chess.com"),
		"text for number":      games(`"endTime":1000`, `"endTime":"1000"`),
		"game in the future":   games(`"endTime":1000`, `"endTime":99999999999`),
		"time class":           games(`"rapid"`, `"slow"`),
		"SQL as reason":        games(`"resigned"`, `"x'); DROP TABLE games;--"`),
		"illegal move":         games("1... e5", "1... e4"),
		"other review":         games(`"uci":"e2e4","color"`, `"uci":"d2d4","color"`),
		"other position":       games("4P3", "3P4"),
		"unknown verdict":      games(`"class":"best"`, `"class":"superb"`),
		"win chance":           games(`"win":0.5`, `"win":5`),
		"illegal engine line":  games(`"san":["e4","e5"]`, `"san":["e4","e4"]`),
		"no review":            games(`"body":{`, `"body":null,"x":{`),
		"puzzle past the end":  games(`"ply":1,"streak"`, `"ply":9,"streak"`),
		"chat role":            games(`"role":"player"`, `"role":"system"`),
		"computer game":        games(`"moves":["f2f3"`, `"moves":["f2f4"`),
		"impossible level":     games(`"level":1`, `"level":99`),
		"blunder off position": games("6P1/5P2", "6P1/6P1"),
	} {
		t.Run(name, func(t *testing.T) {
			to := empty(t)
			_, err := load(to, raw, false)
			if !errors.Is(err, ErrImport) {
				t.Fatalf("got %v", err)
			}
			t.Log(err)
			if n, _ := to.Count(context.Background(), Filter{Username: "Me"}); n != 0 {
				t.Errorf("%d games were saved", n)
			}
		})
	}
	other := empty(t)
	must(t, other.SetUsername(context.Background(), "Ann"))
	if _, err := load(other, whole, false); !errors.Is(err, ErrImport) {
		t.Errorf("someone else's file: %v", err)
	}
}

// A file of a few kilobytes must not take the memory of its unpacked size.
func TestZipBomb(t *testing.T) {
	files := export(t, filled(t))
	files[gamesFile] = strings.Repeat(" ", maxLine+1)
	if _, err := load(empty(t), pack(files), false); !errors.Is(err, ErrImport) {
		t.Errorf("long line: %v", err)
	}
	files = export(t, filled(t))
	files[progressFile] += strings.Repeat(" ", maxSmall)
	if _, err := load(empty(t), pack(files), false); !errors.Is(err, ErrImport) {
		t.Errorf("long file: %v", err)
	}
}
