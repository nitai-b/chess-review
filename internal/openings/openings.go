// Package openings names openings and knows which positions are book theory.
// The data is the CC0 set from github.com/lichess-org/chess-openings.
package openings

import (
	"embed"
	"strings"
	"sync"

	"github.com/corentings/chess/v2"
)

//go:embed data/*.tsv
var data embed.FS

type Opening struct {
	ECO  string `json:"eco"`
	Name string `json:"name"`
}

// book maps every position on the way to a named opening; positions that have
// no name of their own map to nil.
var book = sync.OnceValue(load)

func load() map[string]*Opening {
	out := map[string]*Opening{}
	seen := map[string]*chess.Position{"": chess.StartingPosition()}
	for _, letter := range "abcde" {
		raw, err := data.ReadFile("data/" + string(letter) + ".tsv")
		if err != nil {
			panic(err)
		}
		for _, row := range strings.Split(strings.TrimSpace(string(raw)), "\n")[1:] {
			col := strings.Split(strings.TrimSpace(row), "\t")
			if len(col) != 3 {
				continue
			}
			pos, path := seen[""], ""
			for _, san := range strings.Fields(col[2]) {
				if strings.HasSuffix(san, ".") {
					continue
				}
				path += " " + san
				next, ok := seen[path]
				if !ok {
					m, err := chess.AlgebraicNotation{}.Decode(pos, san)
					if err != nil {
						panic("opening data: " + row + ": " + err.Error())
					}
					next = pos.Update(m)
					seen[path] = next
					if k := key(next); out[k] == nil {
						out[k] = nil
					}
				}
				pos = next
			}
			out[key(pos)] = &Opening{ECO: col[0], Name: col[1]}
		}
	}
	return out
}

// key identifies a position regardless of move counters and of an en passant
// square, so transpositions match.
func key(p *chess.Position) string {
	f := strings.Fields(p.String())
	return strings.Join(f[:3], " ")
}

// Lookup reports whether the position is theory, and its name if it has one.
func Lookup(p *chess.Position) (o *Opening, inBook bool) {
	o, inBook = book()[key(p)]
	return o, inBook
}
