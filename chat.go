package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/corentings/chess/v2"

	"github.com/nitai-b/chess-review/internal/coach"
	"github.com/nitai-b/chess-review/internal/engine"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

const (
	maxQuestion = 2000 // bytes
	maxHistory  = 20   // earlier messages sent along with a question
)

// chats keeps track of the questions being answered, at most one per game.
type chats struct {
	mu      sync.Mutex
	pending map[int64]*question
}

type question struct {
	text   string
	cancel context.CancelFunc
}

const coachPrompt = `You are the friendly chess coach in a game review app. You are talking with the person who played this game.

How to answer:
- Match their level, which you can judge by their rating. Use plain words and explain a chess term the first time you use it.
- Be short: two to four sentences, unless they ask for more. Plain text without markdown or headings.
- Talk about ideas and what to look for next time, not engine scores. Say "you" for them and "your opponent" for the other side.
- Be kind but honest.

Getting the chess right matters most. You are not reliable at calculating in your head, so:
- For the moves played, rely on the review below, which comes from Stockfish.
- For anything else, such as "what if I had played ...", call the analyse tool before you answer. Never claim that a move works, fails, wins or loses something unless the review or the tool shows it.
- If you don't know, say so.

To show moves on their board, write them like this: [[17: Nxd4 Qa4 c6]]. The number is the ply of the position the first move is played from, as in the table (a move in row N is played from position N-1). Use it for the one or two lines that matter, in place of writing out the moves, and only with moves from the review or the tool.

You only help with this game and with chess in general.`

// gameBrief describes a reviewed game for the coach.
func gameBrief(g store.Game, you chess.Color) string {
	var b strings.Builder
	name := func(p store.Player) string {
		if p.Rating == 0 { // the computer
			return p.Name
		}
		return fmt.Sprintf("%s (%d)", p.Name, p.Rating)
	}
	fmt.Fprintf(&b, "\n\nTHE GAME\nWhite: %s. Black: %s. Result: %s by %s. Time control: %s. Opening: %s.\n",
		name(g.White), name(g.Black), g.Outcome, g.Reason, cmp.Or(g.TimeControl, "none"), g.Opening)
	if you != chess.NoColor {
		fmt.Fprintf(&b, "You are coaching %s.\n", you.Name())
	}
	b.WriteString("\nREVIEW: ply, move, verdict, score after it (positive is good for White), seconds spent, then what the app told the player.\n")
	r := g.Review
	for i, m := range r.Moves {
		dots := "."
		if m.Color == "black" {
			dots = "..."
		}
		fmt.Fprintf(&b, "%d | %d%s %s | %s | %s", i+1, m.Number, dots, m.SAN, m.Class, scoreText(r.Positions[i+1].Score))
		if m.Spent != nil {
			fmt.Fprintf(&b, " | %.0fs", *m.Spent)
		}
		if m.Better != nil || m.Threat != nil {
			fmt.Fprintf(&b, " | %s", m.Note)
			if m.Better != nil {
				fmt.Fprintf(&b, " Better: %s (%s)", strings.Join(m.Better.SAN, " "), m.Better.Text)
			}
			if m.Threat != nil {
				fmt.Fprintf(&b, " Punished by: %s (%s)", strings.Join(m.Threat.SAN, " "), m.Threat.Text)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *Server) playerColor(ctx context.Context, g store.Game) chess.Color {
	user, err := s.store.Username(ctx)
	switch {
	case err != nil || user == "":
	case strings.EqualFold(user, g.White.Name):
		return chess.White
	case strings.EqualFold(user, g.Black.Name):
		return chess.Black
	}
	return chess.NoColor
}

func scoreText(s engine.Score) string {
	switch {
	case s.Mate == nil:
		return fmt.Sprintf("%+.1f", float64(s.CP)/100)
	case *s.Mate > 0:
		return fmt.Sprintf("White mates in %d", *s.Mate)
	case *s.Mate < 0:
		return fmt.Sprintf("Black mates in %d", -*s.Mate)
	}
	return "checkmate"
}

// follow plays SAN moves from the position after a ply of the game.
func follow(r *review.Review, ply int, moves []string) (*chess.Position, error) {
	if ply < 0 || ply >= len(r.Positions) {
		return nil, fmt.Errorf("ply must be from 0 to %d", len(r.Positions)-1)
	}
	opt, err := chess.FEN(r.Positions[ply].FEN)
	if err != nil {
		return nil, err
	}
	pos := chess.NewGame(opt).Position()
	for _, san := range moves {
		m, err := chess.AlgebraicNotation{}.Decode(pos, san)
		if err != nil {
			var legal []string
			for _, m := range pos.ValidMoves() {
				legal = append(legal, chess.AlgebraicNotation{}.Encode(pos, &m))
			}
			return nil, fmt.Errorf("%s is not legal with %s to move in %s. Legal moves: %s", san, pos.Turn().Name(), pos.String(), strings.Join(legal, " "))
		}
		pos = pos.Update(m)
	}
	return pos, nil
}

func describe(pos *chess.Position) string {
	return fmt.Sprintf("%s to move. FEN: %s\n%s", pos.Turn().Name(), pos.String(), pos.Board().Draw())
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusBadRequest, "Bad game.")
		return
	}
	messages, err := s.store.Chat(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	out := map[string]any{"messages": messages, "coaches": s.coaches(), "with": s.pickCoach(r.Context(), "").ID}
	s.chats.mu.Lock()
	if q := s.chats.pending[id]; q != nil {
		out["pending"] = q.text
	}
	s.chats.mu.Unlock()
	reply(w, out)
}

// clearChat forgets a conversation, and stops the answer being written.
func (s *Server) clearChat(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, http.StatusBadRequest, "Bad game.")
		return
	}
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	if q := s.chats.pending[id]; q != nil {
		q.cancel()
		delete(s.chats.pending, id)
	}
	if err := s.store.ClearChat(r.Context(), id); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *Server) chatCount(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.ChatCount(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int{"count": n})
}

// clearChats forgets every conversation, those still being written included.
func (s *Server) clearChats(w http.ResponseWriter, r *http.Request) {
	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	for id, q := range s.chats.pending {
		q.cancel()
		delete(s.chats.pending, id)
	}
	if err := s.store.ClearChats(r.Context()); err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int{"count": 0})
}

// ask answers a question as a stream of JSON lines. It carries on when the
// browser goes away, as phones do, so that the answer is there later.
func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string
		Ply  int      // the position on the board
		Line []string // moves tried out from there
		With string   // which coach
	}
	if !read(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || len(in.Text) > maxQuestion {
		problem(w, http.StatusBadRequest, "Ask something, in under 2,000 characters.")
		return
	}
	who := s.pickCoach(r.Context(), in.With)
	if who.ID == "" {
		problem(w, http.StatusServiceUnavailable, "Neither Claude Code nor Codex is installed on the computer that runs this app.")
		return
	}
	g, ok := s.load(w, r)
	if !ok {
		return
	}
	if g.Review == nil {
		problem(w, http.StatusConflict, "Review this game first.")
		return
	}
	pos, err := follow(g.Review, in.Ply, in.Line)
	if err != nil {
		problem(w, http.StatusBadRequest, "That is not a position from this game.")
		return
	}
	history, err := s.store.Chat(r.Context(), g.ID)
	if err != nil {
		fail(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Minute)
	defer cancel()
	q := &question{text: in.Text, cancel: cancel}
	s.chats.mu.Lock()
	if s.chats.pending[g.ID] != nil {
		s.chats.mu.Unlock()
		problem(w, http.StatusConflict, "I'm still working on your last question.")
		return
	}
	if s.chats.pending == nil {
		s.chats.pending = map[int64]*question{}
	}
	s.chats.pending[g.ID] = q
	s.chats.mu.Unlock()

	you := s.playerColor(ctx, g)
	g.Review.Explain(you, nil)
	var prompt strings.Builder
	if len(history) > 0 {
		prompt.WriteString("The conversation so far:\n")
		for _, m := range history[max(0, len(history)-maxHistory):] {
			who := "Player"
			if m.Role == "coach" {
				who = "You"
			}
			fmt.Fprintf(&prompt, "%s: %s\n", who, m.Text)
		}
		prompt.WriteString("\n")
	}
	fmt.Fprintf(&prompt, "On their board is the position at ply %d", in.Ply)
	if len(in.Line) > 0 {
		fmt.Fprintf(&prompt, " after trying out %s", strings.Join(in.Line, " "))
	}
	fmt.Fprintf(&prompt, ". %s\nThe player asks: %s", describe(pos), in.Text)

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	flush := http.NewResponseController(w)
	send := func(v any) {
		json.NewEncoder(w).Encode(v) // fails once the browser is gone, which is fine
		flush.Flush()
	}
	tool := analyseTool
	tool.URL = fmt.Sprintf("%s/mcp/%d", s.local, g.ID)
	tool.Call = func(ctx context.Context, args json.RawMessage) (string, error) { return s.analyse(ctx, g, args) }
	answer, err := who.Ask(ctx, coach.Request{
		System: coachPrompt + gameBrief(g, you), Prompt: prompt.String(), Model: s.models[who.ID], Tool: tool,
	}, func(e coach.Event) { send(e) })

	s.chats.mu.Lock()
	defer s.chats.mu.Unlock()
	if s.chats.pending[g.ID] != q { // cleared in the meantime
		send(map[string]string{"error": "Stopped."})
		return
	}
	delete(s.chats.pending, g.ID)
	if err == nil {
		err = s.store.AddChat(s.ctx, g.ID, in.Ply, in.Text, answer)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("That took too long. Try again.")
	}
	if err != nil {
		send(map[string]string{"error": err.Error()})
		return
	}
	send(map[string]string{"answer": answer})
}

// pickCoach finds the coach to ask: the one named, else the one used last,
// else the first there is. A name that is given is remembered.
func (s *Server) pickCoach(ctx context.Context, id string) coach.Coach {
	all := s.coaches()
	last, _ := s.store.ChatWith(ctx)
	for _, want := range []string{id, last} {
		for _, c := range all {
			if c.ID == want {
				if want != last {
					s.store.SetChatWith(ctx, want) // only a preference
				}
				return c
			}
		}
	}
	if len(all) == 0 {
		return coach.Coach{}
	}
	return all[0]
}

// localURL is where a program on this machine reaches the server.
func localURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

var analyseTool = coach.Tool{
	Name:        "analyse",
	Description: "Plays moves from a position of this game and asks Stockfish for the two best continuations. Use it for any move or idea that the review does not cover.",
	Schema: map[string]any{
		"type": "object", "required": []string{"ply", "moves"}, "additionalProperties": false,
		"properties": map[string]any{
			"ply":   map[string]any{"type": "integer", "description": "Position to start from: 0 is the start of the game, N is after row N of the review."},
			"moves": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Moves to play from there in algebraic notation, both sides in turn, such as [\"Nxd4\", \"Qa4\"]. May be empty."},
		},
	},
}

// tools is a small MCP server that lets the coach check its ideas about a game.
func (s *Server) tools(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     json.RawMessage
		Method string
		Params struct {
			ProtocolVersion string
			Name            string
			Arguments       json.RawMessage
		}
	}
	if !read(w, r, &in) {
		return
	}
	if len(in.ID) == 0 { // a notification
		w.WriteHeader(http.StatusAccepted)
		return
	}
	out := map[string]any{"jsonrpc": "2.0", "id": in.ID}
	switch in.Method {
	case "initialize":
		out["result"] = map[string]any{"protocolVersion": in.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "chess-review", "version": "1"}}
	case "ping":
		out["result"] = map[string]any{}
	case "tools/list":
		out["result"] = map[string]any{"tools": []any{map[string]any{"name": analyseTool.Name, "description": analyseTool.Description, "inputSchema": analyseTool.Schema}}}
	case "tools/call":
		text, err := "", errors.New("there is no such tool")
		if in.Params.Name == analyseTool.Name {
			g, ok := s.load(w, r)
			if !ok {
				return
			}
			text, err = s.analyse(r.Context(), g, in.Params.Arguments)
		}
		if err != nil {
			text = err.Error()
		}
		out["result"] = map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}, "isError": err != nil}
	default:
		out["error"] = map[string]any{"code": -32601, "message": "Method not found"}
	}
	reply(w, out)
}

func (s *Server) analyse(ctx context.Context, g store.Game, args json.RawMessage) (string, error) {
	var in struct {
		Ply   int
		Moves []string
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if g.Review == nil {
		return "", errors.New("this game has no review")
	}
	pos, err := follow(g.Review, in.Ply, in.Moves)
	if err != nil {
		return "", err
	}
	text := describe(pos)
	switch pos.Status() {
	case chess.NoMethod:
	case chess.Checkmate:
		return text + "\nCheckmate.", nil
	default:
		return text + "\nA draw.", nil
	}
	if s.engineError != "" {
		return "", errors.New(s.engineError)
	}
	lines, err := s.explorer.Analyse(ctx, pos.String(), presets["standard"], 2)
	if err != nil {
		return "", err
	}
	for i, l := range review.Readable(pos, lines, 8) {
		text += fmt.Sprintf("\nBest line %d: %s (score %s, positive is good for White)", i+1, strings.Join(l.SAN, " "), scoreText(l.Score))
	}
	return text, nil
}
