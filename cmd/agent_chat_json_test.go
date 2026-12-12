package cmd

import (
	"encoding/json"
	"testing"
)

func TestChatJSONResult_Golden(t *testing.T) {
	res := chatJSONResult{
		Reply:     "Xin chào!",
		RunID:     "run-123",
		Usage:     map[string]any{"input_tokens": 120, "output_tokens": 15},
		ToolCalls: []string{"read_file", "web_search"},
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `{"reply":"Xin chào!","run_id":"run-123","usage":{"input_tokens":120,"output_tokens":15},"tool_calls":["read_file","web_search"]}`
	if string(b) != want {
		t.Fatalf("golden mismatch:\ngot:  %s\nwant: %s", string(b), want)
	}

	errRes := chatJSONResult{Error: "gateway is not running"}
	eb, _ := json.Marshal(errRes)
	const wantErr = `{"reply":"","error":"gateway is not running"}`
	if string(eb) != wantErr {
		t.Fatalf("error golden mismatch:\ngot:  %s\nwant: %s", string(eb), wantErr)
	}
}
