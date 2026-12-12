package precheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunHTTPJSON(t *testing.T) {
	body := `{"data":{"latest_id":"msg-42"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	spec := Spec{Type: TypeHTTPJSON, URL: srv.URL, JSONPath: "$.data.latest_id"}
	res, err := Run(context.Background(), spec, "", srv.Client(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.HasNew || res.NextCursor != "msg-42" {
		t.Fatalf("got %+v, want HasNew=true NextCursor=msg-42", res)
	}

	// Same cursor → skipped
	res2, err := Run(context.Background(), spec, "msg-42", srv.Client(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res2.HasNew {
		t.Fatalf("expected HasNew=false when cursor matches, got %+v", res2)
	}

	// Empty array → skipped
	body = `{"data":{"items":[]}}`
	res3, err := Run(context.Background(), Spec{Type: TypeHTTPJSON, URL: srv.URL, JSONPath: "data.items"}, "", srv.Client(), nil)
	if err != nil || res3.HasNew {
		t.Fatalf("expected HasNew=false for empty array, got %+v err=%v", res3, err)
	}
}

func TestRunHTTPJSON_ErrorNotSkipped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, err := Run(context.Background(), Spec{Type: TypeHTTPJSON, URL: srv.URL}, "c1", srv.Client(), nil)
	if err == nil {
		t.Fatal("expected error on 503, must not treat error as nothing new")
	}
}

func TestRunMCPReadonly(t *testing.T) {
	called := false
	res, err := Run(context.Background(), Spec{Type: TypeMCPReadonlyTool, MCPTool: "list_items", JSONPath: "0.id"}, "old", nil,
		func(_ context.Context, _, tool string, _ map[string]any) (string, error) {
			called = true
			return `[{"id":"item-9"}]`, nil
		})
	if err != nil || !called || !res.HasNew || res.NextCursor != "item-9" {
		t.Fatalf("got res=%+v called=%v err=%v", res, called, err)
	}
}
