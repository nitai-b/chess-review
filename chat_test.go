package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/coach"
	"github.com/nitai-b/chess-review/internal/review"
	"github.com/nitai-b/chess-review/internal/store"
)

func chatServer(t *testing.T, script string) (*store.Store, func(method, path, body string) (int, string)) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	game := chesscom.Game{URL: "a", PGN: "1. e4 e5 *", EndTime: 1, Rules: "chess", White: chesscom.Side{Username: "me", Result: "win"}, Black: chesscom.Side{Username: "ann"}}
	if _, err := db.SaveMonth(ctx, "me", "2026/12", time.Now(), []chesscom.Game{game}); err != nil {
		t.Fatal(err)
	}
	parsed, err := review.Parse(game.PGN)
	if err != nil {
		t.Fatal(err)
	}
	rev := &review.Review{}
	for _, p := range parsed.Positions {
		rev.Positions = append(rev.Positions, review.Position{FEN: p.String()})
	}
	for i, color := range []string{"white", "black"} {
		rev.Moves = append(rev.Moves, review.Move{SAN: parsed.SAN[i], UCI: parsed.UCI[i], Color: color, Number: 1, Class: "good"})
	}
	if err := db.SaveReview(ctx, 1, rev); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := &Server{store: db, ctx: ctx, coaches: func() []coach.Coach { return []coach.Coach{coach.At("claude", program)} }, engineError: "no engine"}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return db, func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0, ""
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
}

func TestChat(t *testing.T) {
	// Answers with what it was asked, so the test can look at it.
	db, call := chatServer(t, `q=$(tail -n 1); echo "{\"type\":\"result\",\"result\":\"$q\"}"`)
	if code, body := call("POST", "/api/games/1/chat", `{"text":"why?","ply":1,"line":["d5"]}`); code != 200 || !strings.Contains(body, `"answer":"The player asks: why?"`) {
		t.Fatalf("%d %s", code, body)
	}
	if _, body := call("GET", "/api/games/1/chat", ""); !strings.Contains(body, `"id":"claude"`) || !strings.Contains(body, `"role":"coach"`) || strings.Contains(body, "pending") {
		t.Error(body)
	}
	for _, bad := range []string{`{"text":" "}`, `{"text":"x","ply":9}`, `{"text":"x","ply":1,"line":["Ke7x"]}`} {
		if code, body := call("POST", "/api/games/1/chat", bad); code != 400 {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if _, body := call("GET", "/api/chats", ""); !strings.Contains(body, `"count":1`) {
		t.Error(body)
	}
	call("DELETE", "/api/chats", "")
	if _, body := call("GET", "/api/chats", ""); !strings.Contains(body, `"count":0`) {
		t.Error(body)
	}
	call("POST", "/api/games/1/chat", `{"text":"again"}`)
	call("DELETE", "/api/games/1/chat", "")
	if m, _ := db.Chat(context.Background(), 1); len(m) != 0 {
		t.Errorf("not cleared: %v", m)
	}
}

func TestChatStops(t *testing.T) {
	db, call := chatServer(t, "exec sleep 20")
	answered := make(chan string)
	go func() { _, body := call("POST", "/api/games/1/chat", `{"text":"why?"}`); answered <- body }()
	for i := 0; ; i++ {
		if _, body := call("GET", "/api/games/1/chat", ""); strings.Contains(body, `"pending":"why?"`) {
			break
		} else if i > 200 {
			t.Fatal("never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code, _ := call("POST", "/api/games/1/chat", `{"text":"again"}`); code != 409 {
		t.Errorf("a second question gave %d", code)
	}
	call("DELETE", "/api/games/1/chat", "")
	select {
	case body := <-answered:
		if !strings.Contains(body, "error") {
			t.Error(body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if m, _ := db.Chat(context.Background(), 1); len(m) != 0 {
		t.Errorf("kept a stopped question: %v", m)
	}
}

func TestTools(t *testing.T) {
	_, call := chatServer(t, "")
	for body, want := range map[string]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`:                                         `"protocolVersion":"2025-06-18"`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`:                                                                                   `"name":"analyse"`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"analyse","arguments":{"ply":2,"moves":["Ke4"]}}}`:                 `Legal moves:`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"analyse","arguments":{"ply":0,"moves":["f3","e5","g4","Qh4#"]}}}`: `Checkmate`,
		`{"jsonrpc":"2.0","id":5,"method":"nope"}`:                                                                                         `-32601`,
	} {
		if code, got := call("POST", "/mcp/1", body); code != 200 || !strings.Contains(got, want) {
			t.Errorf("%s\n%d %s", body, code, got)
		}
	}
	if code, _ := call("POST", "/mcp/1", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); code != 202 {
		t.Errorf("notification: %d", code)
	}
}

func TestLocalURL(t *testing.T) {
	for addr, want := range map[string]string{"127.0.0.1:7071": "http://127.0.0.1:7071", ":80": "http://127.0.0.1:80", "0.0.0.0:80": "http://127.0.0.1:80", "[::1]:80": "http://[::1]:80"} {
		if got := localURL(addr); got != want {
			t.Errorf("%s: %s", addr, got)
		}
	}
}
