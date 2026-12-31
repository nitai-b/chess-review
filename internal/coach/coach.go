// Package coach asks questions through an AI program installed on this
// machine: Claude Code or Codex. Those do their own sign-in, so the answers
// count towards whatever plan their user has; nothing here sees a credential.
package coach

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Request is one question with everything needed to answer it.
type Request struct {
	System string
	Prompt string // includes the conversation so far
	Model  string // empty for the program's own default
	Tool   Tool
}

// Tool is the one thing the coach can do besides talk.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Call        func(ctx context.Context, args json.RawMessage) (string, error)
	URL         string // the same tool on an MCP server
}

// Event reports progress. An answer may start over after a look at the board.
type Event struct {
	Delta    string `json:"delta,omitempty"`
	Checking bool   `json:"checking,omitempty"` // using a tool; drop the text so far
}

// Coach is a program that can answer.
type Coach struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	path string
	ask  func(ctx context.Context, path, dir string, r Request, emit func(Event)) (string, error)
}

// Find lists the programs that are installed, the default first.
func Find() []Coach {
	var out []Coach
	for _, c := range []Coach{{ID: "claude", Name: "Claude", ask: askClaude}, {ID: "codex", Name: "ChatGPT", ask: askCodex}} {
		if c.path = find(c.ID); c.path != "" {
			out = append(out, c)
		}
	}
	return out
}

// At is a coach whose program is at the given path.
func At(id, path string) Coach {
	if id == "codex" {
		return Coach{ID: id, Name: "ChatGPT", path: path, ask: askCodex}
	}
	return Coach{ID: "claude", Name: "Claude", path: path, ask: askClaude}
}

func find(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	// A service has a shorter PATH than a terminal, which has these too.
	nvm, _ := filepath.Glob(filepath.Join(home, ".nvm/versions/node/*/bin", name))
	slices.Reverse(nvm) // roughly newest first
	for _, p := range append([]string{filepath.Join(home, ".local/bin", name), filepath.Join(home, ".npm-global/bin", name)}, nvm...) {
		if p, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	return ""
}

// Ask runs the program in an empty directory and returns the full answer.
func (c Coach) Ask(ctx context.Context, r Request, emit func(Event)) (string, error) {
	dir, err := os.MkdirTemp("", "chess-review-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	answer, err := c.ask(ctx, c.path, dir, r, emit)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil && strings.TrimSpace(answer) == "" {
		err = errNoAnswer
	}
	return strings.TrimSpace(answer), err
}

var errNoAnswer = errors.New("there was no answer")

func command(ctx context.Context, path, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	// Programs from npm need the node that is installed next to them.
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Cancel = func() error {
		if runtime.GOOS == "windows" { // it has no signals
			return cmd.Process.Kill()
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// stopped explains a program that quit without an answer.
func stopped(name string, err error, stderr string) error {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	return fmt.Errorf("%s stopped (%v): %s", name, err, lines[len(lines)-1])
}
