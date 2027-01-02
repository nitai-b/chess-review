package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/coach"
	"github.com/nitai-b/chess-review/internal/patterns"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
	"github.com/nitai-b/chess-review/web"
)

const pageSize = 50

var validUsername = regexp.MustCompile(`^[A-Za-z0-9_-]{1,50}$`)

type Server struct {
	store       *store.Store
	api         *chesscom.Client
	syncer      *Syncer
	reviewer    *Reviewer
	explorer    *Explorer
	offered     sync.Map  // answers to puzzles that were shown as good ones, by offer
	opponent    *Explorer // plays against you
	digests     patterns.Cache
	engineError string // set when no engine was found

	ctx     context.Context // ends when the app stops
	playing sync.Mutex      // one change to a match at a time
	copying sync.Mutex      // one export or import at a time
	chats   chats
	coaches func() []coach.Coach // who can answer questions
	models  map[string]string    // model per coach, empty for its default
	local   string               // URL of this server on this machine
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("PUT /api/user", s.setUser)
	mux.HandleFunc("PUT /api/auto", s.setAuto)
	mux.HandleFunc("PUT /api/history", s.setHistory)
	mux.HandleFunc("GET /api/home", s.home)
	mux.HandleFunc("POST /api/sync", s.sync)
	mux.HandleFunc("GET /api/games", s.games)
	mux.HandleFunc("GET /api/games/{id}", s.game)
	mux.HandleFunc("POST /api/games/{id}/review", s.review)
	mux.HandleFunc("GET /api/games/{id}/chat", s.chat)
	mux.HandleFunc("POST /api/games/{id}/chat", s.ask)
	mux.HandleFunc("DELETE /api/games/{id}/chat", s.clearChat)
	mux.HandleFunc("GET /api/export", s.export)
	mux.HandleFunc("POST /api/import", s.importFile)
	mux.HandleFunc("GET /api/chats", s.chatCount)
	mux.HandleFunc("DELETE /api/chats", s.clearChats)
	mux.HandleFunc("POST /mcp/{id}", s.tools)
	mux.HandleFunc("GET /mcp/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusMethodNotAllowed) })
	mux.HandleFunc("POST /api/eval", s.eval)
	mux.HandleFunc("GET /api/patterns", s.patterns)
	mux.HandleFunc("GET /api/progress", s.progress)
	mux.HandleFunc("GET /api/play", s.play)
	mux.HandleFunc("POST /api/play", s.startMatch)
	mux.HandleFunc("POST /api/play/{id}/move", s.playMove)
	mux.HandleFunc("POST /api/play/{id}/resign", s.resign)
	mux.HandleFunc("GET /api/practice", s.nextPractice)
	mux.HandleFunc("POST /api/practice/{id}/{ply}", s.answerPractice)
	mux.HandleFunc("GET /api/practice/{id}/{ply}/others", s.otherAnswers)
	mux.HandleFunc("GET /api/notation", s.notation)
	mux.HandleFunc("POST /api/notation", s.answerNotation)
	static, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(static)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		// Astro puts a hash in the names under _astro, so those never change.
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/_astro/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
	// Stops other websites you visit from driving this local server.
	return http.NewCrossOriginProtection().Handler(mux)
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	auto, err := s.store.Auto(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	history, err := s.store.History(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	since, err := s.store.Since(r.Context(), user, time.Now())
	if err != nil {
		fail(w, err)
		return
	}
	left, err := s.store.Count(r.Context(), store.Filter{Username: user, Reviewed: "no", Since: since})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{
		"username": user, "sync": s.syncer.Status(), "jobs": s.reviewer.Jobs(), "engineError": s.engineError, "history": history,
		"auto": map[string]any{
			"on": auto.On, "perHour": auto.PerHour, "cores": min(auto.Cores, s.reviewer.workers), "maxCores": s.reviewer.workers,
			"left": left, "busy": s.reviewer.Busy(),
		},
	})
}

// setAuto changes the settings that are given and keeps the others.
func (s *Server) setAuto(w http.ResponseWriter, r *http.Request) {
	old, err := s.store.Auto(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	in := old
	if !read(w, r, &in) {
		return
	}
	if in.PerHour < 0 || in.PerHour > 1000 || in.Cores < 1 || in.Cores > s.reviewer.workers {
		problem(w, http.StatusBadRequest, fmt.Sprintf("Pick 0 to 1000 games per hour and 1 to %d cores.", s.reviewer.workers))
		return
	}
	if err := s.store.SetAuto(r.Context(), in); err != nil {
		fail(w, err)
		return
	}
	if !in.On || in.Cores != old.Cores {
		s.reviewer.Interrupt() // so it takes effect at once
	}
	s.reviewer.Wake()
	reply(w, in)
}

func (s *Server) setUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string
		Months   *int // how far back to go, or nil to keep the setting
	}
	if !read(w, r, &in) {
		return
	}
	if !validUsername.MatchString(in.Username) {
		problem(w, http.StatusBadRequest, "That is not a valid chess.com username.")
		return
	}
	if in.Months != nil && !validHistory(w, *in.Months) {
		return
	}
	name, err := s.api.Player(r.Context(), in.Username)
	if errors.Is(err, chesscom.ErrNotFound) {
		problem(w, http.StatusNotFound, "chess.com has no player called "+in.Username+".")
		return
	}
	if err != nil {
		problem(w, http.StatusBadGateway, "Could not reach chess.com: "+err.Error())
		return
	}
	if in.Months != nil {
		if err := s.store.SetHistory(r.Context(), *in.Months); err != nil {
			fail(w, err)
			return
		}
	}
	if err := s.store.SetUsername(r.Context(), name); err != nil {
		fail(w, err)
		return
	}
	s.syncer.Restart(name)
	reply(w, map[string]string{"username": name})
}

// setHistory changes how far back games are fetched and reviewed by
// themselves. Games that are already here stay.
func (s *Server) setHistory(w http.ResponseWriter, r *http.Request) {
	var in struct{ Months *int }
	if !read(w, r, &in) {
		return
	}
	if in.Months == nil {
		problem(w, http.StatusBadRequest, "Say how many months.")
		return
	}
	if !validHistory(w, *in.Months) {
		return
	}
	if err := s.store.SetHistory(r.Context(), *in.Months); err != nil {
		fail(w, err)
		return
	}
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	if user != "" {
		s.syncer.Restart(user)
	}
	s.reviewer.Wake()
	reply(w, map[string]int{"months": *in.Months})
}

func validHistory(w http.ResponseWriter, months int) bool {
	if months < 0 || months > store.MaxHistory {
		problem(w, http.StatusBadRequest, fmt.Sprintf("Pick 1 to %d months, or 0 for everything.", store.MaxHistory))
		return false
	}
	return true
}

func (s *Server) sync(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	if user == "" {
		problem(w, http.StatusConflict, "Set a username first.")
		return
	}
	s.syncer.Start(user)
	reply(w, s.syncer.Status())
}

func (s *Server) games(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	games, total, err := s.store.Games(r.Context(), store.Filter{
		Username: user, TimeClass: q.Get("time"), Result: q.Get("result"), Color: q.Get("color"),
		Opponent: q.Get("opponent"), Reviewed: q.Get("reviewed"), Since: since(q), Limit: pageSize, Offset: (page - 1) * pageSize,
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{"games": games, "total": total, "page": page, "pageSize": pageSize})
}

// since reads ?days=30 as the earliest end time to include, or 0 for all.
func since(q url.Values) int64 {
	if days, _ := strconv.Atoi(q.Get("days")); days > 0 {
		return time.Now().AddDate(0, 0, -days).Unix()
	}
	return 0
}

func (s *Server) patterns(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Username(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	f := store.Filter{Username: user, TimeClass: q.Get("time"), Color: q.Get("color"), Since: since(q), Online: true}
	results, err := s.store.Results(r.Context(), f)
	if err != nil {
		fail(w, err)
		return
	}
	digests, err := s.digests.For(r.Context(), s.store, results)
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, err)
		}
		return
	}
	reply(w, patterns.Summarise(results, digests))
}

// progress lists the chess.com games for the Progress page. The page adds them
// up by month itself, since only the browser knows the player's time zone.
func (s *Server) progress(w http.ResponseWriter, r *http.Request) {
	results, digests, err := s.history(r.Context())
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, err)
		}
		return
	}
	reply(w, patterns.Progress(online(results), digests))
}

func (s *Server) load(w http.ResponseWriter, r *http.Request) (store.Game, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusBadRequest, "Bad game id.")
		return store.Game{}, false
	}
	g, err := s.store.Game(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		problem(w, http.StatusNotFound, "There is no such game.")
		return g, false
	}
	if err != nil {
		fail(w, err)
		return g, false
	}
	return g, true
}

func (s *Server) game(w http.ResponseWriter, r *http.Request) {
	g, ok := s.load(w, r)
	if !ok {
		return
	}
	if g.Review != nil {
		g.Review.Explain(s.playerColor(r.Context(), g), nil)
	}
	reply(w, g)
}

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	var in struct{ Preset string }
	if !read(w, r, &in) {
		return
	}
	nodes, ok := presets[in.Preset]
	if !ok {
		problem(w, http.StatusBadRequest, "Unknown preset.")
		return
	}
	if s.engineError != "" {
		problem(w, http.StatusServiceUnavailable, s.engineError)
		return
	}
	g, ok := s.load(w, r)
	if !ok {
		return
	}
	if err := s.reviewer.Add(r.Context(), g.ID, nodes); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) eval(w http.ResponseWriter, r *http.Request) {
	var in struct{ FEN string }
	if !read(w, r, &in) {
		return
	}
	// Parsing first also keeps anything but a position out of the engine.
	opt, err := chess.FEN(in.FEN)
	if err != nil {
		problem(w, http.StatusBadRequest, "That is not a valid position.")
		return
	}
	if s.engineError != "" {
		problem(w, http.StatusServiceUnavailable, s.engineError)
		return
	}
	pos := chess.NewGame(opt).Position()
	if len(pos.ValidMoves()) == 0 {
		reply(w, map[string]any{"lines": []review.Line{}})
		return
	}
	lines, err := s.explorer.Analyse(r.Context(), pos.String(), presets["standard"], 2)
	if errors.Is(err, context.Canceled) {
		return // the browser moved on
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]any{"lines": review.Readable(pos, lines, 10)})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(into); err != nil {
		problem(w, http.StatusBadRequest, "Bad request body.")
		return false
	}
	return true
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func problem(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, err error) {
	log.Print(err)
	problem(w, http.StatusInternalServerError, "Something went wrong: "+err.Error())
}
