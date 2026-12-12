// Package roomrouter coordinates multi-bot group chat responses so only the best-suited
// department bot(s) respond to unmentioned messages, without duplicate LLM calls across
// separate channel instances.
package roomrouter

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const (
	DefaultThreshold     = 0.6
	DefaultScoreTimeout  = 1500 * time.Millisecond
	DefaultPollWait      = 2 * time.Second
	DefaultPollInterval  = 100 * time.Millisecond
)

// IncomingMessage describes an unmentioned group message for room routing.
type IncomingMessage struct {
	Platform       string
	ChatID         string
	TopicID        string
	MessageKey     string // e.g. Telegram message_id; if empty, derived from sender+text+bucket
	SenderID       string
	SenderUsername string
	SenderIsBot    bool
	Text           string
}

// Result tells a channel instance whether it should respond or stay silent.
type Result struct {
	DecidedAgents []string
	Probs         map[string]float64
	FallbackFixed bool // true on timeout/error/malformed JSON → caller falls back to fixed mode
	PeerBotLoop   bool // true if message came from a peer bot in the same room
}

// Scorer scores candidate member agents for a message.
type Scorer interface {
	Score(ctx context.Context, members []store.ChatRoomMember, text string) (map[string]float64, error)
}

// ProviderScorer uses a background LLM provider to score member agents.
type ProviderScorer struct {
	Provider providers.Provider
	Model    string
}

func (s *ProviderScorer) Score(ctx context.Context, members []store.ChatRoomMember, text string) (map[string]float64, error) {
	if s.Provider == nil {
		return nil, fmt.Errorf("no background provider")
	}
	var sb strings.Builder
	sb.WriteString("You are a group chat message router. Score each bot (0.0 to 1.0) on how likely it should answer the message.\n")
	sb.WriteString("Return ONLY JSON: {\"probs\": {\"<agentId>\": <score>, ...}}\n\nBots:\n")
	for _, m := range members {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", m.AgentID, m.RoleDescription))
	}
	resp, err := s.Provider.Chat(ctx, providers.ChatRequest{
		Messages: []providers.Message{
			{Role: "system", Content: sb.String()},
			{Role: "user", Content: text},
		},
		Model: s.Model,
		Options: map[string]any{
			"temperature": 0.0,
			"max_tokens":  256,
		},
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(resp.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)
	var parsed struct {
		Probs map[string]float64 `json:"probs"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed.Probs) == 0 {
		return nil, fmt.Errorf("malformed scorer json")
	}
	return parsed.Probs, nil
}

type Router struct {
	store        store.RoomStore
	scorer       Scorer
	scoreTimeout time.Duration
	pollWait     time.Duration
	pollInterval time.Duration
	threshold    float64
}

func New(st store.RoomStore, scorer Scorer) *Router {
	return &Router{
		store:        st,
		scorer:       scorer,
		scoreTimeout: DefaultScoreTimeout,
		pollWait:     DefaultPollWait,
		pollInterval: DefaultPollInterval,
		threshold:    DefaultThreshold,
	}
}

// ShouldRespond decides which agent(s) in room should answer msg.
// Returns FallbackFixed=true if room is not in auto mode or if scoring timed out/errored.
func (r *Router) ShouldRespond(ctx context.Context, room *store.ChatRoom, msg IncomingMessage) Result {
	if room == nil || room.Mode != store.RoomModeAuto || len(room.Members) == 0 {
		return Result{FallbackFixed: true}
	}

	// Anti-loop: ignore messages sent by peer bots in the same room.
	if msg.SenderIsBot && isPeerBot(room.Members, msg.SenderUsername, msg.SenderID) {
		return Result{PeerBotLoop: true}
	}

	msgKey := msg.MessageKey
	if msgKey == "" {
		bucket := time.Now().UTC().Unix() / 10
		msgKey = hashText(fmt.Sprintf("%s|%s|%d", msg.SenderID, msg.Text, bucket))[:24]
	}
	msgHash := hashText(msg.Text)

	start := time.Now()
	claimed, err := r.store.ClaimDecision(ctx, &store.RoomDecision{
		Platform:    msg.Platform,
		ChatID:      msg.ChatID,
		MessageKey:  msgKey,
		MessageHash: msgHash,
	})
	if err != nil {
		return Result{FallbackFixed: true}
	}

	if claimed {
		if r.scorer == nil {
			_ = r.store.UpdateDecision(ctx, &store.RoomDecision{
				Platform:   msg.Platform,
				ChatID:     msg.ChatID,
				MessageKey: msgKey,
				Probs:      map[string]float64{"__error__": 1},
				LatencyMS:  int(time.Since(start).Milliseconds()),
			})
			return Result{FallbackFixed: true}
		}
		sctx, cancel := context.WithTimeout(ctx, r.scoreTimeout)
		probs, err := r.scorer.Score(sctx, room.Members, msg.Text)
		cancel()
		if err != nil {
			_ = r.store.UpdateDecision(ctx, &store.RoomDecision{
				Platform:   msg.Platform,
				ChatID:     msg.ChatID,
				MessageKey: msgKey,
				Probs:      map[string]float64{"__error__": 1},
				LatencyMS:  int(time.Since(start).Milliseconds()),
			})
			return Result{FallbackFixed: true}
		}
		decided := selectResponders(room, probs, r.threshold)
		if err := r.store.UpdateDecision(ctx, &store.RoomDecision{
			Platform:      msg.Platform,
			ChatID:        msg.ChatID,
			MessageKey:    msgKey,
			DecidedAgents: decided,
			Probs:         probs,
			LatencyMS:     int(time.Since(start).Milliseconds()),
		}); err != nil {
			return Result{FallbackFixed: true}
		}
		return Result{DecidedAgents: decided, Probs: probs}
	}

	// Loser: poll for the winner's decision up to pollWait.
	deadline := time.Now().Add(r.pollWait)
	for time.Now().Before(deadline) {
		dec, err := r.store.GetDecision(ctx, msg.Platform, msg.ChatID, msgKey)
		if err == nil && dec != nil && len(dec.Probs) > 0 {
			if _, hasErr := dec.Probs["__error__"]; hasErr {
				return Result{FallbackFixed: true}
			}
			return Result{DecidedAgents: dec.DecidedAgents, Probs: dec.Probs}
		}
		select {
		case <-ctx.Done():
			return Result{FallbackFixed: true}
		case <-time.After(r.pollInterval):
		}
	}
	return Result{FallbackFixed: true}
}

func selectResponders(room *store.ChatRoom, probs map[string]float64, threshold float64) []string {
	type cand struct {
		agent string
		prob  float64
	}
	var cands []cand
	for _, m := range room.Members {
		if p := probs[m.AgentID]; p >= threshold {
			cands = append(cands, cand{agent: m.AgentID, prob: p})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].prob != cands[j].prob {
			return cands[i].prob > cands[j].prob
		}
		return cands[i].agent < cands[j].agent
	})
	maxResp := room.MaxResponders
	if maxResp <= 0 {
		maxResp = 1
	}
	if len(cands) > maxResp {
		cands = cands[:maxResp]
	}
	if len(cands) > 0 {
		out := make([]string, len(cands))
		for i, c := range cands {
			out[i] = c.agent
		}
		return out
	}
	if !room.SilentIfNone && room.FallbackAgent != "" {
		return []string{room.FallbackAgent}
	}
	return []string{}
}

func isPeerBot(members []store.ChatRoomMember, username, senderID string) bool {
	u := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(username), "@"))
	hasConfiguredUsername := false
	for _, m := range members {
		bu := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(m.BotUsername), "@"))
		if bu != "" {
			hasConfiguredUsername = true
			if bu == u || bu == strings.ToLower(senderID) {
				return true
			}
		}
	}
	// If no bot_username is configured on any member, treat any bot message in auto mode as potential peer loop.
	return !hasConfiguredUsername && len(members) > 0
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", sum[:])
}
