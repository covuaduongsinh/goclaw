package feishu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
)

func TestSendApprovalCardAndActionTrigger(t *testing.T) {
	var sentBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tok","expire":7200}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&sentBody)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"message_id":"om_1"}}`))
	}))
	defer srv.Close()

	client := NewLarkClient("app", "sec", srv.URL)
	ch := &Channel{
		BaseChannel: channels.NewBaseChannel("feishu", nil, nil),
		client:      client,
	}

	err := ch.SendApprovalCard(context.Background(), "oc_chat1", channels.ApprovalCard{
		RequestID:       "0193a5b0-7000-7000-8000-000000000099",
		ToolName:        "message",
		EffectClass:     "outward",
		PayloadRedacted: `{"text":"hello"}`,
		RequestedBy:     "alice",
		ExpiresAt:       time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("SendApprovalCard error: %v", err)
	}
	if sentBody["msg_type"] != "interactive" {
		t.Fatalf("msg_type = %v, want interactive", sentBody["msg_type"])
	}

	var gotSender, gotReq string
	var gotApprove bool
	ch.SetApprovalDecider(func(_ context.Context, channelType, senderID, reqID string, approve bool) (string, error) {
		gotSender = senderID
		gotReq = reqID
		gotApprove = approve
		return "✅ Approved", nil
	})

	payload := []byte(`{
		"schema": "2.0",
		"header": {"event_type": "card.action.trigger"},
		"event": {
			"operator": {"open_id": "ou_boss"},
			"action": {"value": {"action": "ap_a", "request_id": "0193a5b0-7000-7000-8000-000000000099"}},
			"context": {"open_chat_id": "oc_chat1"}
		}
	}`)
	ch.handleCardActionEvent(context.Background(), payload)

	if gotSender != "ou_boss" || gotReq != "0193a5b0-7000-7000-8000-000000000099" || !gotApprove {
		t.Fatalf("unexpected decider call: sender=%q req=%q approve=%v", gotSender, gotReq, gotApprove)
	}
}
