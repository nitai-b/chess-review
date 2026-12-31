package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/nitai-b/chess-review/internal/store"
)

const dbName = "chess-review.db"

const usage = `Usage:
  chess-review [options]                    run the app
  chess-review export [-data dir] [file]    save games, reviews, progress and chats to a zip file
  chess-review check  [-data dir] file      check a zip file and show what importing it would add
  chess-review import [-data dir] file      check it and add it
  chess-review version
`

func exportName(now time.Time) string { return "chess-review-" + now.Format("2006-01-02") + ".zip" }

// spool is a temporary file that is gone once it is closed.
func spool() (*os.File, func(), error) {
	f, err := os.CreateTemp("", "chess-review-*.zip")
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close(); os.Remove(f.Name()) }, nil
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	s.copying.Lock()
	defer s.copying.Unlock()
	// Written to a file first, so that a failure is not half a download.
	f, done, err := spool()
	if err != nil {
		fail(w, err)
		return
	}
	defer done()
	m, err := s.store.Export(r.Context(), f)
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+exportName(time.Now())+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Skipped", strconv.Itoa(m.Skipped))
	http.ServeContent(w, r, "", time.Time{}, f)
}

// importFile takes a zip file as the body. Without ?save=1 it only tells what
// importing it would add.
func (s *Server) importFile(w http.ResponseWriter, r *http.Request) {
	s.copying.Lock()
	defer s.copying.Unlock()
	f, done, err := spool()
	if err != nil {
		fail(w, err)
		return
	}
	defer done()
	size, err := io.Copy(f, http.MaxBytesReader(w, r.Body, store.MaxImport))
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		problem(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("That file is too large. The limit is %d MB.", store.MaxImport>>20))
		return
	}
	if err != nil {
		problem(w, http.StatusBadRequest, "The file did not arrive in full. Try again.")
		return
	}
	in, err := store.ReadImport(r.Context(), f, size)
	if err == nil {
		s.playing.Lock()
		defer s.playing.Unlock()
		var rep store.Report
		if rep, err = s.store.Import(r.Context(), in, r.URL.Query().Get("save") != "1"); err == nil {
			if user, err := s.store.Username(r.Context()); err == nil && user != "" && r.URL.Query().Get("save") == "1" {
				s.syncer.Start(user) // a new computer starts with this
				s.reviewer.Wake()
			}
			reply(w, rep)
			return
		}
	}
	switch {
	case r.Context().Err() != nil:
	case errors.Is(err, store.ErrImport):
		problem(w, http.StatusUnprocessableEntity, capital(err.Error())+". Nothing was changed.")
	default:
		fail(w, err)
	}
}

func capital(s string) string { return string(s[0]-'a'+'A') + s[1:] }

// command runs export, check or import from the terminal. The app can be
// running at the same time.
func command(name string, args []string) error {
	if name == "version" {
		fmt.Println("chess-review", version)
		return nil
	}
	if name != "export" && name != "check" && name != "import" {
		return fmt.Errorf("unknown command %q\n%s", name, usage)
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	dir := fs.String("data", defaultDataDir(), "directory of the database")
	fs.Parse(args)
	file := fs.Arg(0)
	if fs.NArg() > 1 || file == "" && name != "export" {
		return errors.New("give one file\n" + usage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	path := filepath.Join(*dir, dbName)
	if name == "export" {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("there is nothing to export: %w", err)
		}
		return exportTo(ctx, path, file)
	}

	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	in, err := store.ReadImport(ctx, f, info.Size())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	rep, err := db.Import(ctx, in, name == "check")
	if err != nil {
		return err
	}
	fmt.Printf("%s is a complete export", file)
	if rep.Username != "" {
		fmt.Printf(" of %s", rep.Username)
	}
	fmt.Printf(", made on %s.\n", time.Unix(rep.ExportedAt, 0).Format("2 January 2006 at 15:04"))
	fmt.Printf("%-18s %8s %8s\n", "", "in file", map[bool]string{true: "new", false: "added"}[name == "check"])
	for _, row := range []struct {
		what       string
		all, added int
	}{
		{"Games", rep.Counts.Games, rep.Added.Games}, {"Reviews", rep.Counts.Reviews, rep.Added.Reviews},
		{"Practised puzzles", rep.Counts.Puzzles, rep.Added.Puzzles}, {"Chats", rep.Counts.Chats, rep.Added.Chats},
	} {
		fmt.Printf("%-18s %8d %8d\n", row.what, row.all, row.added)
	}
	return nil
}

func exportTo(ctx context.Context, path, file string) (err error) {
	if file == "" {
		file = exportName(time.Now())
	}
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	// Only for you to read, since chats are in it, and never over another file.
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	m, err := db.Export(ctx, f)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(file)
		return err
	}
	fmt.Printf("Saved %d games, %d reviews, %d practised puzzles and %d chats to %s\n", m.Counts.Games, m.Counts.Reviews, m.Counts.Puzzles, m.Counts.Chats, file)
	if m.Skipped > 0 {
		log.Printf("%d games were left out because something is wrong with them", m.Skipped)
	}
	return nil
}
