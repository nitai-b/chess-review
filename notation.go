package main

import (
	"net/http"
	"regexp"
	"strings"
)

// lessonGames is how many games the notation lessons take their boards from.
const lessonGames = 24

var (
	comments   = regexp.MustCompile(`\s*\{[^}]*\}`) // clock times, which are most of a PGN
	lessonItem = regexp.MustCompile(`^([a-h][1-8]|[A-Za-z]{1,12})$`)
)

// notation gives the notation lessons their boards, and what to repeat.
func (s *Server) notation(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	owed, err := s.store.Owed(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	sample, err := s.store.Sample(r.Context(), user, lessonGames)
	if err != nil {
		fail(w, err)
		return
	}
	type game struct {
		ID       int64  `json:"id"`
		Opponent string `json:"opponent"`
		EndTime  int64  `json:"endTime"`
		PGN      string `json:"pgn"`
	}
	games := []game{}
	for _, g := range sample {
		opponent := g.White.Name
		if strings.EqualFold(opponent, user) {
			opponent = g.Black.Name
		}
		games = append(games, game{g.ID, opponent, g.EndTime, comments.ReplaceAllString(g.PGN, "")})
	}
	reply(w, map[string]any{"owed": owed, "games": games})
}

func (s *Server) answerNotation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []string
		Right bool
	}
	if !read(w, r, &in) {
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 4 {
		problem(w, http.StatusBadRequest, "Give one to four items.")
		return
	}
	for _, item := range in.Items {
		if !lessonItem.MatchString(item) {
			problem(w, http.StatusBadRequest, "Unknown item.")
			return
		}
	}
	if err := s.store.SaveNotation(r.Context(), in.Items, in.Right); err != nil {
		fail(w, err)
		return
	}
	owed, err := s.store.Owed(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, owed)
}
