package coach

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// askClaude runs Claude Code for a single answer.
func askClaude(ctx context.Context, path, dir string, r Request, emit func(Event)) (string, error) {
	servers, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"board": map[string]string{"type": "http", "url": r.Tool.URL}}})
	if err != nil {
		return "", err
	}
	// It gets the board tool and nothing else: no files, no shell, no web, and
	// none of the user's own instructions or settings.
	cmd := command(ctx, path, dir, "-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--restricted", "--setting-sources=", "--tools", "", "--strict-mcp-config", "--mcp-config", string(servers),
		"--allowedTools", "mcp__board", "--permission-prompts", "none", "--disable-slash-commands", "--no-session-persistence",
		"--model", r.Model, "--effort", "low", "--system-prompt", r.System)
	cmd.Stdin = strings.NewReader(r.Prompt)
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
	if err := cmd.Wait(); err != nil && errors.Is(readErr, errNoAnswer) {
		return "", stopped("Claude Code", err, stderr.String())
	}
	return answer, readErr
}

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
