package coach

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	out := `{"type":"system","subtype":"init"}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Let me look."}}}
{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"It "}}}
not json
{"type":"result","is_error":false,"result":"It hangs the bishop."}`
	var got string
	answer, err := parse(strings.NewReader(out), func(e Event) {
		if e.Checking {
			got = ""
		}
		got += e.Delta
	})
	if err != nil || answer != "It hangs the bishop." || got != "It " {
		t.Errorf("%q %q %v", answer, got, err)
	}
	if _, err := parse(strings.NewReader(`{"type":"result","is_error":true,"result":"Not logged in"}`), nil); err == nil || !strings.Contains(err.Error(), "Not logged in") {
		t.Errorf("want the reason, got %v", err)
	}
	if _, err := parse(strings.NewReader(""), nil); err != errNoAnswer {
		t.Errorf("got %v", err)
	}
}
