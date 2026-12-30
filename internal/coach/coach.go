// Package coach asks questions through the Claude Code program installed on
// this machine. That program does its own sign-in, so the answers count
// towards whatever plan its user has; nothing here ever sees a credential.
package coach

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Request is one question with everything needed to answer it.
type Request struct {
	System string
	Prompt string // includes the conversation so far
	Model  string
	Tools  string // URL of the MCP server with the tools it may use
}

// Event reports progress. An answer may start over after a look at the board.
type Event struct {
	Delta    string `json:"delta,omitempty"`
	Checking bool   `json:"checking,omitempty"` // using a tool; drop the text so far
}

// Find returns the path of the claude program, or "".
func Find() string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	if p, err := exec.LookPath(filepath.Join(home, ".local/bin/claude")); err == nil {
		return p
	}
	return ""
}

// Ask runs the program and returns the full answer.
func Ask(ctx context.Context, path string, r Request, emit func(Event)) (string, error) {
	servers, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"board": map[string]string{"type": "http", "url": r.Tools}}})
	if err != nil {
		return "", err
	}
	// It gets the board tool and nothing else: no files, no shell, no web, and
	// none of the user's own instructions or settings.
	cmd := exec.CommandContext(ctx, path, "-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--restricted", "--setting-sources=", "--tools", "", "--strict-mcp-config", "--mcp-config", string(servers),
		"--allowedTools", "mcp__board", "--permission-prompts", "none", "--disable-slash-commands", "--no-session-persistence",
		"--model", r.Model, "--effort", "low", "--system-prompt", r.System)
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(r.Prompt)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	answer, readErr := parse(out, emit)
	io.Copy(io.Discard, out)
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if readErr != nil {
		if errors.Is(readErr, errNoAnswer) && waitErr != nil {
			return "", fmt.Errorf("Claude Code stopped: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
		}
		return "", readErr
	}
	return answer, nil
}

var errNoAnswer = errors.New("Claude Code gave no answer")

// parse reads the program's output, one JSON object per line.
func parse(r io.Reader, emit func(Event)) (string, error) {
	in := bufio.NewReader(r)
	answer, err := "", errNoAnswer
	for {
		line, readErr := in.ReadBytes('\n')
		var m struct {
			Type    string
			Result  string
			IsError bool `json:"is_error"`
			Event   struct {
				Type  string
				Delta struct{ Type, Text string }
				Block struct{ Type string } `json:"content_block"`
			}
		}
		if json.Unmarshal(line, &m) == nil {
			switch {
			case m.Type == "stream_event" && m.Event.Delta.Type == "text_delta":
				emit(Event{Delta: m.Event.Delta.Text})
			case m.Type == "stream_event" && m.Event.Type == "content_block_start" && m.Event.Block.Type == "tool_use":
				emit(Event{Checking: true})
			case m.Type == "result" && m.IsError:
				err = fmt.Errorf("Claude Code says: %s", m.Result)
			case m.Type == "result" && strings.TrimSpace(m.Result) != "":
				answer, err = strings.TrimSpace(m.Result), nil
			}
		}
		if readErr == io.EOF {
			return answer, err
		}
		if readErr != nil {
			return "", readErr
		}
	}
}
