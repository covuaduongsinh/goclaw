package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRunTracesExportNDJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/runs/run-99/events.ndjson" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte("{\"seq\":1,\"run_id\":\"run-99\",\"type\":\"run.status\"}\n"))
	}))
	defer srv.Close()
	withTraceTestGateway(t, srv)

	outFile := filepath.Join(t.TempDir(), "run.ndjson")
	if err := runTracesExportNDJSON("run-99", outFile); err != nil {
		t.Fatalf("runTracesExportNDJSON: %v", err)
	}
	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if string(data) != "{\"seq\":1,\"run_id\":\"run-99\",\"type\":\"run.status\"}\n" {
		t.Fatalf("unexpected content: %q", string(data))
	}
}
