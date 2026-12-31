// chess-review imports your chess.com games and reviews them with Stockfish.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/nitai-b/chess-review/internal/chesscom"
	"github.com/nitai-b/chess-review/internal/coach"
	"github.com/nitai-b/chess-review/internal/store"
)

func main() {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		if err := command(os.Args[1], os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "chess-review:", err)
			os.Exit(1)
		}
		return
	}
	addr := flag.String("addr", "127.0.0.1:7071", "address to listen on")
	dir := flag.String("data", defaultDataDir(), "directory for the database and the engine")
	enginePath := flag.String("engine", "", "UCI engine (default: stockfish in -data, then in PATH)")
	workers := flag.Int("workers", max(1, runtime.NumCPU()-1), "engines to run in parallel")
	model := flag.String("chat-model", "sonnet", "Claude model that answers questions about a game")
	codexModel := flag.String("codex-model", "", "Codex model that does the same (default: the one Codex is set to)")
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, usage, "\nOptions of the app itself:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*addr, *dir, *enginePath, map[string]string{"claude": *model, "codex": *codexModel}, max(1, *workers)); err != nil {
		log.Fatal(err)
	}
}

func run(addr, dir, enginePath string, models map[string]string, workers int) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(dir, dbName))
	if err != nil {
		return err
	}
	defer db.Close()

	srv := &Server{store: db, api: chesscom.New(), ctx: ctx, coaches: coach.Find, models: models, local: localURL(addr)}
	path, err := findEngine(enginePath, dir)
	if err != nil {
		srv.engineError = "Stockfish was not found. Run `make engine`, then restart chess-review."
		log.Print(srv.engineError)
	}
	srv.reviewer, err = NewReviewer(ctx, db, path, workers)
	if err != nil {
		return err
	}
	srv.syncer = &Syncer{ctx: ctx, api: srv.api, store: db, done: srv.reviewer.Wake}
	srv.explorer, srv.opponent = NewExplorer(path, false), NewExplorer(path, true)
	defer srv.explorer.Close()
	defer srv.opponent.Close()

	reviewerDone := make(chan struct{})
	go func() { defer close(reviewerDone); srv.reviewer.Run(ctx) }()
	defer func() { stop(); <-reviewerDone }()

	go srv.syncer.Repeat(15 * time.Minute)

	hs := &http.Server{Addr: addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		hs.Shutdown(c)
	}()
	log.Printf("chess-review is at http://%s", addr)
	if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func findEngine(path, dir string) (string, error) {
	if path != "" {
		return exec.LookPath(path)
	}
	if p, err := exec.LookPath(filepath.Join(dir, "stockfish")); err == nil {
		return p, nil
	}
	return exec.LookPath("stockfish")
}

func defaultDataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "chess-review")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/share/chess-review")
}
