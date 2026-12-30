package patterns

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

type Opening struct {
	Name     string   `json:"name"`
	Color    string   `json:"color"`
	Games    int      `json:"games"`
	Wins     int      `json:"wins"`
	Draws    int      `json:"draws"`
	Losses   int      `json:"losses"`
	Score    float64  `json:"score"`    // points per game, 0 to 1
	Accuracy *float64 `json:"accuracy"` // over the reviewed games
	Reviewed int      `json:"reviewed"`
	rank     float64
}

// Group counts moves and slips in one situation.
type Group struct {
	Key   string `json:"key"`
	Moves int    `json:"moves"`
	Slips int    `json:"slips"`
}

type Cause struct {
	Key   review.Cause `json:"key"`
	Count int          `json:"count"`
}

// Moment is a single costly move.
type Moment struct {
	GameID   int64        `json:"gameId"`
	Ply      int          `json:"ply"`
	Number   int          `json:"number"`
	Color    string       `json:"color"`
	SAN      string       `json:"san"`
	Class    review.Class `json:"class"`
	Note     string       `json:"note"`
	Loss     float64      `json:"loss"`
	Opponent string       `json:"opponent"`
	EndTime  int64        `json:"endTime"`
}

// Conversion counts games that reached a position and how many went well.
type Conversion struct {
	Games int `json:"games"`
	Good  int `json:"good"`
}

type Report struct {
	Games     int        `json:"games"`
	Wins      int        `json:"wins"`
	Draws     int        `json:"draws"`
	Losses    int        `json:"losses"`
	Reviewed  int        `json:"reviewed"`
	Accuracy  *float64   `json:"accuracy"`
	Moves     int        `json:"moves"`
	Slips     int        `json:"slips"`
	Winning   Conversion `json:"winning"` // had a winning position; won
	Losing    Conversion `json:"losing"`  // had a losing position; did not lose
	MinGames  int        `json:"minGames"`
	Openings  []Opening  `json:"openings"` // weakest first
	Phase     []Group    `json:"phase"`
	Clock     []Group    `json:"clock"`
	Situation []Group    `json:"situation"`
	Piece     []Group    `json:"piece"`
	Causes    []Cause    `json:"causes"`
	Worst     []Moment   `json:"worst"`
}

const (
	winningChance = 0.8 // about four pawns up
	worstShown    = 10
	// An opening's score is ranked as if this many average games were added,
	// so a couple of bad days cannot put a rare opening on top.
	priorGames = 10
)

func Summarise(results []store.Result, digests map[int64]*Digest) *Report {
	r := &Report{Games: len(results), Openings: []Opening{}, Worst: []Moment{}, MinGames: 3}
	if len(results) >= 200 {
		r.MinGames = 10
	}
	phases := groups("opening", "middlegame", "endgame")
	clocks := groups("plenty", "half", "quarter", "tenth")
	situations := groups("ahead", "level", "behind")
	pieces := groups("P", "N", "B", "R", "Q", "K")
	causes := map[review.Cause]int{}
	openings := map[string]*Opening{}
	points, accuracy := 0.0, 0.0

	for _, g := range results {
		points += g.Points
		o := opening(openings, g)
		switch g.Points {
		case 1:
			r.Wins++
			o.Wins++
		case 0:
			r.Losses++
			o.Losses++
		default:
			r.Draws++
			o.Draws++
		}
		o.Games++

		d := digests[g.ID]
		if d == nil || g.Accuracy == nil {
			continue
		}
		r.Reviewed++
		accuracy += *g.Accuracy
		o.Reviewed++
		if o.Accuracy == nil {
			o.Accuracy = new(float64)
		}
		*o.Accuracy += *g.Accuracy // divided below
		if d.best >= winningChance {
			r.Winning.Games++
			if g.Points == 1 {
				r.Winning.Good++
			}
		}
		if d.low <= 1-winningChance {
			r.Losing.Games++
			if g.Points > 0 {
				r.Losing.Good++
			}
		}
		for _, m := range d.moves {
			r.Moves++
			count(phases, m.phase, m.slip)
			count(clocks, m.clock, m.slip)
			count(situations, m.situation, m.slip)
			count(pieces, m.piece, m.slip)
			if !m.slip {
				continue
			}
			r.Slips++
			causes[m.move.Cause]++
			r.Worst = append(r.Worst, Moment{
				GameID: g.ID, Ply: m.ply, Number: m.move.Number, Color: m.move.Color, SAN: m.move.SAN, Class: m.move.Class,
				Note: m.move.Note, Loss: m.move.Loss, Opponent: g.Opponent, EndTime: g.EndTime,
			})
		}
	}

	if r.Reviewed > 0 {
		accuracy /= float64(r.Reviewed)
		r.Accuracy = &accuracy
	}
	for _, o := range openings {
		if o.Games < r.MinGames {
			continue
		}
		won := float64(o.Wins) + float64(o.Draws)/2
		o.Score = won / float64(o.Games)
		o.rank = (won + priorGames*points/float64(r.Games)) / float64(o.Games+priorGames)
		if o.Accuracy != nil {
			*o.Accuracy /= float64(o.Reviewed)
		}
		r.Openings = append(r.Openings, *o)
	}
	slices.SortFunc(r.Openings, func(a, b Opening) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(b.Games, a.Games), cmp.Compare(a.Name+a.Color, b.Name+b.Color))
	})
	// Stable, so equally bad moments stay newest first.
	slices.SortStableFunc(r.Worst, func(a, b Moment) int { return cmp.Compare(b.Loss, a.Loss) })
	r.Worst = r.Worst[:min(worstShown, len(r.Worst))]

	r.Phase, r.Clock, r.Situation, r.Piece = phases, clocks, situations, pieces
	for _, k := range []review.Cause{review.Hangs, review.LosesMaterial, review.MissesMaterial, review.AllowsTactic, review.MissesTactic, review.AllowsMate, review.MissesMate, review.Positional} {
		r.Causes = append(r.Causes, Cause{k, causes[k]})
	}
	slices.SortStableFunc(r.Causes, func(a, b Cause) int { return cmp.Compare(b.Count, a.Count) })
	return r
}

func groups(keys ...string) []Group {
	out := make([]Group, len(keys))
	for i, k := range keys {
		out[i].Key = k
	}
	return out
}

func count(in []Group, key string, slip bool) {
	for i := range in {
		if in[i].Key == key {
			in[i].Moves++
			if slip {
				in[i].Slips++
			}
		}
	}
}

func opening(all map[string]*Opening, g store.Result) *Opening {
	color := "black"
	if g.White {
		color = "white"
	}
	name := family(g.Opening)
	o := all[color+name]
	if o == nil {
		o = &Opening{Name: name, Color: color}
		all[color+name] = o
	}
	return o
}

// family drops the variation from chess.com's opening name, which has no
// separator: "Sicilian Defense Najdorf Variation" becomes "Sicilian Defense".
func family(name string) string {
	words := strings.Fields(name)
	for i, w := range words {
		switch w {
		case "Defense", "Opening", "Game", "Gambit", "Attack", "System", "Countergambit":
			end := i + 1
			if end < len(words) && (words[end] == "Accepted" || words[end] == "Declined") {
				end++
			}
			return strings.Join(words[:end], " ")
		}
	}
	if name == "" || name == "Undefined" {
		return "Unnamed opening"
	}
	return name
}
