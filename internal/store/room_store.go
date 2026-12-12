package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const (
	RoomModeFixed = "fixed"
	RoomModeAuto  = "auto"
)

type ChatRoom struct {
	ID            uuid.UUID        `json:"id"`
	TenantID      uuid.UUID        `json:"tenantId"`
	Platform      string           `json:"platform"`
	ChatID        string           `json:"chatId"`
	TopicID       string           `json:"topicId,omitempty"`
	Mode          string           `json:"mode"` // fixed | auto
	FallbackAgent string           `json:"fallbackAgent,omitempty"`
	MaxResponders int              `json:"maxResponders"`
	SilentIfNone  bool             `json:"silentIfNone"`
	Members       []ChatRoomMember `json:"members,omitempty"`
	CreatedAt     time.Time        `json:"createdAt"`
	UpdatedAt     time.Time        `json:"updatedAt"`
}

type ChatRoomMember struct {
	ID                uuid.UUID `json:"id"`
	RoomID            uuid.UUID `json:"roomId"`
	ChannelInstanceID string    `json:"channelInstanceId"`
	AgentID           string    `json:"agentId"`
	RoleDescription   string    `json:"roleDescription"`
	BotUsername       string    `json:"botUsername,omitempty"`
}

type RoomDecision struct {
	ID            uuid.UUID          `json:"id"`
	TenantID      uuid.UUID          `json:"tenantId"`
	Platform      string             `json:"platform"`
	ChatID        string             `json:"chatId"`
	MessageKey    string             `json:"messageKey"`
	MessageHash   string             `json:"messageHash"`
	DecidedAgents []string           `json:"decidedAgents"`
	Probs         map[string]float64 `json:"probs"`
	LatencyMS     int                `json:"latencyMs"`
	CreatedAt     time.Time          `json:"createdAt"`
}

type RoomStore interface {
	ListRooms(ctx context.Context) ([]ChatRoom, error)
	GetRoomByTarget(ctx context.Context, platform, chatID, topicID string) (*ChatRoom, error)
	UpsertRoom(ctx context.Context, room *ChatRoom) error
	DeleteRoom(ctx context.Context, id uuid.UUID) error
	ClaimDecision(ctx context.Context, d *RoomDecision) (bool, error)
	UpdateDecision(ctx context.Context, d *RoomDecision) error
	GetDecision(ctx context.Context, platform, chatID, messageKey string) (*RoomDecision, error)
	ListDecisions(ctx context.Context, limit int) ([]RoomDecision, error)
	PurgeDecisionsOlderThan(ctx context.Context, cutoff time.Time) (int64, error)
}
