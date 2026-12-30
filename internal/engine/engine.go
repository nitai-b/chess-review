// Package engine drives a UCI chess engine such as Stockfish.
package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Score is an evaluation. Mate is the number of moves to mate, negative when
// the side is being mated; it is nil for an ordinary centipawn score.
type Score struct {
	CP   int  `json:"cp"`
	Mate *int `json:"mate,omitempty"`
}

// Neg returns the score from the other side's point of view.
func (s Score) Neg() Score {
	if s.Mate != nil {
		m := -*s.Mate
		return Score{Mate: &m}
	}
	return Score{CP: -s.CP}
}

// Line is one principal variation, scored for the side to move.
type Line struct {
	Score Score
	Depth int
	PV    []string // UCI moves
}

type Engine struct {
	Name  string
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
}

// Start launches the engine with one search thread.
func Start(path string, hashMB int) (*Engine, error) {
	cmd := exec.Command(path)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start engine: %w", err)
	}
	e := &Engine{cmd: cmd, in: in, lines: make(chan string, 256)}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			e.lines <- sc.Text()
		}
		close(e.lines)
		cmd.Wait()
	}()

	e.send("uci")
	if err := e.until("uciok", 20*time.Second, func(l string) {
		if n, ok := strings.CutPrefix(l, "id name "); ok {
			e.Name = n
		}
	}); err != nil {
		e.Close()
		return nil, err
	}
	e.send("setoption name Threads value 1")
	e.send("setoption name Hash value " + strconv.Itoa(hashMB))
	if err := e.NewGame(); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

func (e *Engine) send(s string) { io.WriteString(e.in, s+"\n") }

func (e *Engine) until(token string, limit time.Duration, each func(string)) error {
	timeout := time.After(limit)
	for {
		select {
		case l, ok := <-e.lines:
			if !ok {
				return errors.New("engine exited unexpectedly")
			}
			if l == token || strings.HasPrefix(l, token+" ") {
				return nil
			}
			if each != nil {
				each(l)
			}
		case <-timeout:
			return fmt.Errorf("engine did not answer %q in time", token)
		}
	}
}

// NewGame clears what the engine remembers from earlier searches.
func (e *Engine) NewGame() error {
	e.send("ucinewgame")
	e.send("isready")
	return e.until("readyok", 20*time.Second, nil)
}

// Close kills the engine. It keeps no state worth saving.
func (e *Engine) Close() {
	e.in.Close()
	e.cmd.Process.Kill()
	go func() { // let the reader finish if its buffer was full
		for range e.lines {
		}
	}()
}

// Analyse searches the position reached by playing moves from fen and returns
// up to multiPV lines, best first. Passing the moves rather than the final
// position lets the engine see repetitions. When ctx is cancelled the search
// is stopped and the engine stays usable. Any other error means it is not.
func (e *Engine) Analyse(ctx context.Context, fen string, moves []string, nodes, multiPV int) ([]Line, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pos := "position fen " + fen
	if len(moves) > 0 {
		pos += " moves " + strings.Join(moves, " ")
	}
	e.send("setoption name MultiPV value " + strconv.Itoa(multiPV))
	e.send(pos)
	e.send("go nodes " + strconv.Itoa(nodes))
	stop := context.AfterFunc(ctx, func() { e.send("stop") })
	defer stop()

	found := make([]Line, multiPV)
	err := e.until("bestmove", 3*time.Minute, func(l string) {
		if n, line, ok := parseInfo(l); ok && n <= multiPV {
			found[n-1] = line
		}
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := found[:0]
	for _, l := range found {
		if len(l.PV) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// parseInfo reads an "info ... score ... pv ..." line. Bound scores are
// skipped because they are not real evaluations.
func parseInfo(s string) (multiPV int, line Line, ok bool) {
	f := strings.Fields(s)
	if len(f) == 0 || f[0] != "info" {
		return 0, line, false
	}
	multiPV = 1
	scored := false
	for i := 1; i < len(f); i++ {
		if f[i] == "string" || strings.HasSuffix(f[i], "bound") {
			return 0, line, false
		}
		if f[i] == "pv" {
			line.PV = f[i+1:]
			break
		}
		if i+1 >= len(f) {
			break
		}
		switch f[i] {
		case "depth":
			line.Depth, _ = strconv.Atoi(f[i+1])
			i++
		case "multipv":
			multiPV, _ = strconv.Atoi(f[i+1])
			i++
		case "score":
			if i+2 >= len(f) {
				return 0, line, false
			}
			n, err := strconv.Atoi(f[i+2])
			if err != nil {
				return 0, line, false
			}
			if f[i+1] == "mate" {
				line.Score = Score{Mate: &n}
			} else {
				line.Score = Score{CP: n}
			}
			scored = true
			i += 2
		}
	}
	return multiPV, line, scored && len(line.PV) > 0 && multiPV > 0
}
