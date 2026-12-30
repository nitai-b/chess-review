package coach

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// codexOff are the abilities Codex has by default that a chess coach does not
// need. What remains runs in a read-only sandbox with nobody to approve more.
var codexOff = []string{
	"shell_tool", "unified_exec", "view_image", "apps", "plugins", "remote_plugin", "hooks", "goals", "multi_agent",
	"browser_use", "browser_use_external", "in_app_browser", "computer_use", "image_generation", "sleep_tool", "tool_suggest",
}

// codexMessage is a JSON-RPC message from the app server.
type codexMessage struct {
	ID     json.RawMessage
	Method string
	Params struct {
		Delta     string
		Tool      string
		Arguments json.RawMessage
		Item      struct{ Type, Text string }
		Turn      struct {
			Status string
			Error  *struct{ Message string }
		}
	}
	Result json.RawMessage
	Error  *struct{ Message string }
}

// codexSession talks to `codex app-server`, the interface Codex has for apps.
type codexSession struct {
	in   io.Writer
	out  *bufio.Reader
	next int
}

func (s *codexSession) send(v map[string]any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.in.Write(append(b, '\n'))
	return err
}

func (s *codexSession) read() (codexMessage, error) {
	for {
		line, err := s.out.ReadBytes('\n')
		var m codexMessage
		if json.Unmarshal(line, &m) == nil {
			return m, nil
		}
		if err != nil {
			return m, err
		}
	}
}

// call sends a request and waits for its result, skipping notifications.
func (s *codexSession) call(method string, params map[string]any, into any) error {
	s.next++
	id := fmt.Sprint(s.next)
	if err := s.send(map[string]any{"id": s.next, "method": method, "params": params}); err != nil {
		return err
	}
	for {
		m, err := s.read()
		if err != nil {
			return err
		}
		if m.Method != "" || string(m.ID) != id {
			continue
		}
		if m.Error != nil {
			return fmt.Errorf("Codex says: %s", m.Error.Message)
		}
		return json.Unmarshal(m.Result, into)
	}
}

func askCodex(ctx context.Context, path, dir string, r Request, emit func(Event)) (string, error) {
	args := []string{"app-server"}
	for _, f := range codexOff {
		args = append(args, "-c", "features."+f+"=false")
	}
	cmd := command(ctx, path, dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	answer, err := (&codexSession{in: in, out: bufio.NewReader(out)}).ask(ctx, dir, r, emit)
	in.Close() // which ends the server
	io.Copy(io.Discard, out)
	if waitErr := cmd.Wait(); waitErr != nil && errors.Is(err, io.EOF) {
		return "", stopped("Codex", waitErr, stderr.String())
	}
	return answer, err
}

func (s *codexSession) ask(ctx context.Context, dir string, r Request, emit func(Event)) (string, error) {
	var ignored json.RawMessage
	if err := s.call("initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "chess_review", "title": "Chess review", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true, "requestAttestation": false}, // for dynamicTools
	}, &ignored); err != nil {
		return "", err
	}
	if err := s.send(map[string]any{"method": "initialized"}); err != nil {
		return "", err
	}
	var account struct {
		Account  json.RawMessage
		Requires bool `json:"requiresOpenaiAuth"`
	}
	if err := s.call("account/read", map[string]any{}, &account); err != nil {
		return "", err
	}
	if account.Requires && (len(account.Account) == 0 || string(account.Account) == "null") {
		return "", errors.New("Codex is not signed in. Run `codex login` on the computer that runs this app, then ask again.")
	}

	// The user's own MCP servers have no place in a chat about chess.
	var config struct {
		Config struct {
			Servers map[string]json.RawMessage `json:"mcp_servers"`
		}
	}
	if err := s.call("config/read", map[string]any{}, &config); err != nil {
		return "", err
	}
	servers := map[string]any{}
	for name := range config.Config.Servers {
		servers[name] = map[string]bool{"enabled": false}
	}
	start := map[string]any{
		"cwd": dir, "ephemeral": true, "approvalPolicy": "never", "sandbox": "read-only", "baseInstructions": r.System,
		"dynamicTools": []any{map[string]any{"type": "function", "name": r.Tool.Name, "description": r.Tool.Description, "inputSchema": r.Tool.Schema}},
		"config": map[string]any{
			"mcp_servers": servers, "web_search": "disabled", "project_doc_max_bytes": 0, "skills.include_instructions": false,
			"include_environment_context": false, "include_permissions_instructions": false, "include_apps_instructions": false,
		},
	}
	if r.Model != "" {
		start["model"] = r.Model
	}
	var thread struct{ Thread struct{ ID string } }
	if err := s.call("thread/start", start, &thread); err != nil {
		return "", err
	}
	s.next++
	turn := s.next
	if err := s.send(map[string]any{"id": turn, "method": "turn/start", "params": map[string]any{
		"threadId": thread.Thread.ID, "effort": "low", "input": []any{map[string]any{"type": "text", "text": r.Prompt, "text_elements": []any{}}},
	}}); err != nil {
		return "", err
	}

	answer, written := "", false
	for {
		m, err := s.read()
		if err != nil {
			return "", err
		}
		switch {
		case m.Method == "" && string(m.ID) == fmt.Sprint(turn) && m.Error != nil:
			return "", fmt.Errorf("Codex says: %s", m.Error.Message)
		case m.Method == "item/tool/call" && m.Params.Tool == r.Tool.Name:
			emit(Event{Checking: true})
			written = false
			text, err := r.Tool.Call(ctx, m.Params.Arguments)
			if err != nil {
				text = err.Error()
			}
			if err := s.send(map[string]any{"id": m.ID, "result": map[string]any{
				"contentItems": []any{map[string]string{"type": "inputText", "text": text}}, "success": err == nil}}); err != nil {
				return "", err
			}
		case m.Method != "" && len(m.ID) > 0: // it wants a permission, or something else we don't do
			if err := s.send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "Not available here."}}); err != nil {
				return "", err
			}
		case m.Method == "item/started" && m.Params.Item.Type == "agentMessage" && written:
			emit(Event{Checking: true}) // what came before was only a remark
			written = false
		case m.Method == "item/agentMessage/delta":
			emit(Event{Delta: m.Params.Delta})
			written = true
		case m.Method == "item/completed" && m.Params.Item.Type == "agentMessage":
			answer = m.Params.Item.Text
		case m.Method == "turn/completed":
			if e := m.Params.Turn.Error; e != nil {
				return "", fmt.Errorf("Codex says: %s", e.Message)
			}
			return answer, nil
		}
	}
}
