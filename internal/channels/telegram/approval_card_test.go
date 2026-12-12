package telegram

import (
	"context"
	"errors"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
)

func TestApprovalDeciderCallbackParsing(t *testing.T) {
	ch := &Channel{}
	var gotChannelType, gotSender, gotReq string
	var gotApprove bool
	ch.SetApprovalDecider(func(_ context.Context, channelType, senderID, reqID string, approve bool) (string, error) {
		gotChannelType = channelType
		gotSender = senderID
		gotReq = reqID
		gotApprove = approve
		if senderID == "999" {
			return "", errors.New("not approver")
		}
		return "✅ Approved", nil
	})
	decider := ch.approvalDecider.Load()
	if decider == nil || *decider == nil {
		t.Fatal("expected approvalDecider to be set")
	}
	res, err := (*decider)(context.Background(), channels.TypeTelegram, "123", "req-1", true)
	if err != nil || res != "✅ Approved" {
		t.Fatalf("got (%q, %v), want (✅ Approved, nil)", res, err)
	}
	if gotChannelType != channels.TypeTelegram || gotSender != "123" || gotReq != "req-1" || !gotApprove {
		t.Fatalf("unexpected callback args: %s %s %s %v", gotChannelType, gotSender, gotReq, gotApprove)
	}
	if _, err := (*decider)(context.Background(), channels.TypeTelegram, "999", "req-1", true); err == nil {
		t.Fatal("expected error for unauthorized sender")
	}
}
