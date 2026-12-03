package paseo

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestProbeInputRewritesACPSessionCwd(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"cwd":"/host/ws"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/host/ws","mcpServers":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/load","params":{"sessionId":"s","cwd":"/host/ws","mcpServers":[]}}`,
		`not json`,
		`{"jsonrpc":"2.0","id":4,"method":"session/resume","params":{"sessionId":"s","cwd":"/host/ws"}}`,
	}, "\n")
	out, err := io.ReadAll(probeInput(strings.NewReader(in), "/workspaces/probe"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d lines: %q", len(lines), out)
	}
	if lines[0] != strings.Split(in, "\n")[0] || lines[3] != "not json" {
		t.Fatalf("unrelated lines changed: %q", out)
	}
	for i, id := range map[int]int{1: 2, 2: 3, 4: 4} {
		var msg struct {
			ID     int            `json:"id"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal([]byte(lines[i]), &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Params["cwd"] != "/workspaces/probe" || msg.ID != id {
			t.Fatalf("line %d not rewritten: %s", i, lines[i])
		}
	}
	if !strings.Contains(lines[1], `"mcpServers":[]`) || !strings.Contains(lines[2], `"sessionId":"s"`) {
		t.Fatalf("params lost: %q", out)
	}
}
