package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// SetApprovalDecider registers the callback invoked when an approver clicks Approve/Deny on a Lark card.
func (c *Channel) SetApprovalDecider(fn channels.ApprovalDecider) {
	if fn == nil {
		c.approvalDecider.Store(nil)
		return
	}
	c.approvalDecider.Store(&fn)
}

// SendApprovalCard sends an interactive Lark/Feishu card with Approve and Deny buttons.
func (c *Channel) SendApprovalCard(ctx context.Context, chatID string, card channels.ApprovalCard) error {
	if c.client == nil {
		return fmt.Errorf("feishu client not initialized")
	}

	payloadPreview := card.PayloadRedacted
	if len(payloadPreview) > 500 {
		payloadPreview = payloadPreview[:500] + "..."
	}
	var body strings.Builder
	body.WriteString(fmt.Sprintf("**Tool:** `%s` (%s)\n", card.ToolName, card.EffectClass))
	if card.RequestedBy != "" {
		body.WriteString(fmt.Sprintf("**Requested by:** %s\n", card.RequestedBy))
	}
	if payloadPreview != "" && payloadPreview != "{}" {
		body.WriteString(fmt.Sprintf("**Args:**\n```\n%s\n```\n", payloadPreview))
	}
	body.WriteString(fmt.Sprintf("**ID:** `%s`", card.RequestID))

	cardPayload := map[string]any{
		"config": map[string]any{"wide_screen_mode": true},
		"header": map[string]any{
			"template": "orange",
			"title": map[string]any{
				"tag":     "plain_text",
				"content": "🔐 Tool Approval Required",
			},
		},
		"elements": []any{
			map[string]any{
				"tag":     "markdown",
				"content": body.String(),
			},
			map[string]any{
				"tag": "action",
				"actions": []any{
					map[string]any{
						"tag":  "button",
						"type": "primary",
						"text": map[string]any{"tag": "plain_text", "content": "✅ Approve"},
						"value": map[string]string{
							"action":     "ap_a",
							"request_id": card.RequestID,
						},
					},
					map[string]any{
						"tag":  "button",
						"type": "danger",
						"text": map[string]any{"tag": "plain_text", "content": "❌ Deny"},
						"value": map[string]string{
							"action":     "ap_d",
							"request_id": card.RequestID,
						},
					},
				},
			},
		},
	}

	raw, err := json.Marshal(cardPayload)
	if err != nil {
		return fmt.Errorf("marshal approval card: %w", err)
	}
	receiveIDType := resolveReceiveIDType(chatID)
	return c.deliverMessage(ctx, chatID, receiveIDType, "", "interactive", string(raw))
}

type cardActionEvent struct {
	Event struct {
		Operator struct {
			OpenID string `json:"open_id"`
		} `json:"operator"`
		Action struct {
			Value map[string]string `json:"value"`
		} `json:"action"`
		Context struct {
			OpenChatID string `json:"open_chat_id"`
		} `json:"context"`
	} `json:"event"`
}

func (c *Channel) handleCardActionEvent(ctx context.Context, payload []byte) {
	deciderPtr := c.approvalDecider.Load()
	if deciderPtr == nil || *deciderPtr == nil {
		return
	}
	var ev cardActionEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		slog.Debug("feishu: parse card.action.trigger failed", "error", err)
		return
	}
	act := ev.Event.Action.Value["action"]
	reqID := ev.Event.Action.Value["request_id"]
	if (act != "ap_a" && act != "ap_d") || reqID == "" {
		return
	}
	senderID := strings.TrimSpace(ev.Event.Operator.OpenID)
	if senderID == "" {
		return
	}
	ctx = store.WithTenantID(ctx, c.TenantID())
	summary, err := (*deciderPtr)(ctx, channels.TypeFeishu, senderID, reqID, act == "ap_a")
	chatID := ev.Event.Context.OpenChatID
	if chatID == "" {
		chatID = senderID
	}
	msg := summary
	if err != nil {
		msg = "❌ " + err.Error()
	}
	if msg != "" && chatID != "" {
		_ = c.sendText(ctx, chatID, resolveReceiveIDType(chatID), msg, "")
	}
}
