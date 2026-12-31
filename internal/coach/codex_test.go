package coach

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeCodex plays the app server's side, logging what it is sent.
func fakeCodex(t *testing.T, script string) (Coach, string) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	t.Helper()
	dir := t.TempDir()
	path, log := filepath.Join(dir, "codex"), filepath.Join(dir, "log")
	head := "#!/bin/sh\nget() { read -r l; echo \"$l\" >> " + log + "; }\n"
	if err := os.WriteFile(path, []byte(head+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return At("codex", path), log
}

const hello = `get; echo '{"id":1,"result":{}}'
get; get; echo '{"method":"some/notice","params":{}}'; echo '{"id":2,"result":{"account":ACCOUNT,"requiresOpenaiAuth":true}}'
`

func TestCodex(t *testing.T) {
	c, log := fakeCodex(t, strings.Replace(hello, "ACCOUNT", `{"type":"chatgpt"}`, 1)+`
get; echo '{"id":3,"result":{"config":{"mcp_servers":{"mine":{}}}}}'
get; echo '{"id":4,"result":{"thread":{"id":"T"}}}'
get; echo '{"id":5,"result":{}}'
echo '{"method":"item/agentMessage/delta","params":{"delta":"Let me look."}}'
echo '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"Let me look."}}}'
echo '{"id":0,"method":"item/tool/call","params":{"tool":"analyse","arguments":{"ply":3}}}'
get
echo '{"id":1,"method":"item/fileChange/requestApproval","params":{}}'
get
echo '{"method":"item/agentMessage/delta","params":{"delta":"It hangs."}}'
echo '{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"It hangs."}}}'
echo '{"method":"turn/completed","params":{"turn":{"status":"completed","error":null}}}'
`)
	var got string
	tool := Tool{Name: "analyse", Call: func(_ context.Context, args json.RawMessage) (string, error) { return "looked at " + string(args), nil }}
	answer, err := c.Ask(context.Background(), Request{System: "S", Prompt: "P", Tool: tool}, func(e Event) {
		if e.Checking {
			got = ""
		}
		got += e.Delta
	})
	if err != nil || answer != "It hangs." || got != "It hangs." {
		t.Fatalf("%q %q %v", answer, got, err)
	}
	sent, _ := os.ReadFile(log)
	for _, want := range []string{`"mine":{"enabled":false}`, `"sandbox":"read-only"`, `"threadId":"T"`, `looked at {\"ply\":3}`, `Not available here.`} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("never sent %s:\n%s", want, sent)
		}
	}
}

func TestCodexFails(t *testing.T) {
	for script, want := range map[string]string{
		strings.Replace(hello, "ACCOUNT", "null", 1): "codex login",
		"echo broken >&2; exit 3":                    "broken",
	} {
		c, _ := fakeCodex(t, script)
		if _, err := c.Ask(context.Background(), Request{}, func(Event) {}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
