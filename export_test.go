package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/store"
)

func TestExportCommands(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	ctx, from, to := context.Background(), t.TempDir(), t.TempDir()
	db, err := store.Open(filepath.Join(from, dbName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SaveMonth(ctx, "me", "2026/11", time.Now(), []chesscom.Game{{
		URL: "https://www.chess.com/game/live/1", PGN: "1. e4 e5 1-0", EndTime: 1, Rules: "chess", TimeClass: "rapid",
		White: chesscom.Side{Username: "me", Result: "win"}, Black: chesscom.Side{Username: "Ann", Result: "resigned"},
	}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(from, "copy.zip")
	if err := command("export", []string{"-data", from, file}); err != nil {
		t.Fatal(err)
	}
	if err := command("export", []string{"-data", from, file}); err == nil {
		t.Error("an export replaced another file")
	}
	if err := command("export", []string{"-data", filepath.Join(from, "none")}); err == nil {
		t.Error("exported nothing")
	}
	count := func() int {
		db, err := store.Open(filepath.Join(to, dbName))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		n, err := db.Count(ctx, store.Filter{Username: "me"})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for i, name := range []string{"check", "import"} {
		if err := command(name, []string{"-data", to, file}); err != nil {
			t.Fatal(err)
		}
		if n := count(); n != i {
			t.Errorf("%d games after %s", n, name)
		}
	}

	// The same through the app.
	s := &Server{store: db, reviewer: &Reviewer{wake: make(chan struct{}, 1)}}
	w := httptest.NewRecorder()
	s.export(w, httptest.NewRequest("GET", "/api/export", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
		t.Fatal(w.Code, w.Header())
	}
	raw := w.Body.Bytes()
	for _, c := range []struct {
		body []byte
		code int
		want string
	}{{raw, 200, `"added":{"games":0`}, {raw[:len(raw)/2], 422, "Nothing was changed."}} {
		w := httptest.NewRecorder()
		s.importFile(w, httptest.NewRequest("POST", "/api/import", bytes.NewReader(c.body)))
		if w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "chess-review-*.zip")); len(left) > 0 {
		t.Errorf("left behind %v", left)
	}
}
