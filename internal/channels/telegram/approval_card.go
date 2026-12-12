package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// SetApprovalDecider registers the callback invoked when an approver presses Approve/Deny.
func (c *Channel) SetApprovalDecider(fn channels.ApprovalDecider) {
	if fn == nil {
		c.approvalDecider.Store(nil)
		return
	}
	c.approvalDecider.Store(&fn)
}

// SetRoomRouter registers the multi-bot group routing callback.
func (c *Channel) SetRoomRouter(fn channels.RoomRouterFunc) {
	if fn == nil {
		c.roomRouter.Store(nil)
		return
	}
	c.roomRouter.Store(&fn)
}

// CanReadAllGroupMessages reports whether Telegram privacy mode is disabled for this bot.
func (c *Channel) CanReadAllGroupMessages() bool {
	return c.canReadAllGroupMessages.Load()
}

// SendApprovalCard sends an interactive inline-keyboard message to chatID for an approval request.
func (c *Channel) SendApprovalCard(ctx context.Context, chatID string, card channels.ApprovalCard) error {
	if c.bot == nil {
		return fmt.Errorf("telegram bot not initialized")
	}
	cid, err := strconv.ParseInt(strings.TrimSpace(chatID), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid telegram chat_id %q: %w", chatID, err)
	}

	payloadPreview := card.PayloadRedacted
	if len(payloadPreview) > 500 {
		payloadPreview = payloadPreview[:500] + "..."
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("🔐 Tool Approval Required\nTool: %s (%s)\n", card.ToolName, card.EffectClass))
	if card.RequestedBy != "" {
		sb.WriteString(fmt.Sprintf("Requested by: %s\n", card.RequestedBy))
	}
	if payloadPreview != "" && payloadPreview != "{}" {
		sb.WriteString(fmt.Sprintf("Args: %s\n", payloadPreview))
	}
	sb.WriteString(fmt.Sprintf("ID: %s", card.RequestID))

	msg := tu.Message(tu.ID(cid), sb.String())
	msg.ReplyMarkup = &telego.InlineKeyboardMarkup{
		InlineKeyboard: [][]telego.InlineKeyboardButton{
			{
				{Text: "✅ Approve", CallbackData: "ap:a:" + card.RequestID},
				{Text: "❌ Deny", CallbackData: "ap:d:" + card.RequestID},
			},
		},
	}
	_, err = c.bot.SendMessage(ctx, msg)
	return err
}

func (c *Channel) handleApprovalCallback(ctx context.Context, query *telego.CallbackQuery) {
	ctx = store.WithTenantID(ctx, c.TenantID())

	// Format: "ap:a:<uuid>" or "ap:d:<uuid>"
	parts := strings.SplitN(query.Data, ":", 3)
	if len(parts) != 3 || (parts[1] != "a" && parts[1] != "d") || parts[2] == "" {
		_ = c.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: query.ID,
			Text:            "Invalid approval action.",
		})
		return
	}
	approve := parts[1] == "a"
	reqID := parts[2]

	deciderPtr := c.approvalDecider.Load()
	if deciderPtr == nil || *deciderPtr == nil {
		_ = c.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: query.ID,
			Text:            "Approval handler is not configured.",
			ShowAlert:       true,
		})
		return
	}

	senderID := strconv.FormatInt(query.From.ID, 10)
	summary, err := (*deciderPtr)(ctx, channels.TypeTelegram, senderID, reqID, approve)
	if err != nil {
		_ = c.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
			CallbackQueryID: query.ID,
			Text:            err.Error(),
			ShowAlert:       true,
		})
		return
	}

	_ = c.bot.AnswerCallbackQuery(ctx, &telego.AnswerCallbackQueryParams{
		CallbackQueryID: query.ID,
		Text:            summary,
	})

	// Update the card text to remove buttons and show the decision.
	if msg, ok := query.Message.(*telego.Message); ok && msg != nil {
		actor := query.From.Username
		if actor == "" {
			actor = senderID
		}
		updated := fmt.Sprintf("%s\n\n%s (by %s)", msg.Text, summary, actor)
		edit := tu.EditMessageText(tu.ID(msg.Chat.ID), msg.MessageID, updated)
		_, _ = c.bot.EditMessageText(ctx, edit)
	}
}
