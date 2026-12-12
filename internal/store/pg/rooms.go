package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type PGRoomStore struct {
	db *sql.DB
}

func NewPGRoomStore(db *sql.DB) *PGRoomStore {
	return &PGRoomStore{db: db}
}

func tenantForRoom(ctx context.Context) (uuid.UUID, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return uuid.Nil, fmt.Errorf("tenant_id required")
	}
	return tid, nil
}

func (s *PGRoomStore) ListRooms(ctx context.Context) ([]store.ChatRoom, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at
		 FROM chat_rooms WHERE tenant_id = $1 ORDER BY created_at DESC`, tid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rooms []store.ChatRoom
	for rows.Next() {
		var r store.ChatRoom
		if err := rows.Scan(&r.ID, &r.TenantID, &r.Platform, &r.ChatID, &r.TopicID, &r.Mode, &r.FallbackAgent, &r.MaxResponders, &r.SilentIfNone, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		rooms = append(rooms, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range rooms {
		members, err := s.listMembers(ctx, rooms[i].ID)
		if err != nil {
			return nil, err
		}
		rooms[i].Members = members
	}
	return rooms, nil
}

func (s *PGRoomStore) listMembers(ctx context.Context, roomID uuid.UUID) ([]store.ChatRoomMember, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, room_id, channel_instance_id, agent_id, role_description, bot_username
		 FROM chat_room_members WHERE room_id = $1 ORDER BY channel_instance_id ASC`, roomID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ChatRoomMember
	for rows.Next() {
		var m store.ChatRoomMember
		if err := rows.Scan(&m.ID, &m.RoomID, &m.ChannelInstanceID, &m.AgentID, &m.RoleDescription, &m.BotUsername); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *PGRoomStore) GetRoomByTarget(ctx context.Context, platform, chatID, topicID string) (*store.ChatRoom, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	var r store.ChatRoom
	err = s.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at
		 FROM chat_rooms WHERE tenant_id = $1 AND platform = $2 AND chat_id = $3 AND topic_id = $4`,
		tid, platform, chatID, topicID,
	).Scan(&r.ID, &r.TenantID, &r.Platform, &r.ChatID, &r.TopicID, &r.Mode, &r.FallbackAgent, &r.MaxResponders, &r.SilentIfNone, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Members, err = s.listMembers(ctx, r.ID)
	return &r, err
}

func (s *PGRoomStore) UpsertRoom(ctx context.Context, room *store.ChatRoom) error {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if room.ID == uuid.Nil {
		room.ID = uuid.Must(uuid.NewV7())
	}
	if room.Mode == "" {
		room.Mode = store.RoomModeFixed
	}
	if room.MaxResponders <= 0 {
		room.MaxResponders = 1
	}
	now := time.Now().UTC()
	var persistedID uuid.UUID
	if room.ID != uuid.Nil {
		err = tx.QueryRowContext(ctx,
			`UPDATE chat_rooms SET platform=$1, chat_id=$2, topic_id=$3, mode=$4, fallback_agent=$5, max_responders=$6, silent_if_none=$7, updated_at=$8
			 WHERE id=$9 AND tenant_id=$10
			 RETURNING id`,
			room.Platform, room.ChatID, room.TopicID, room.Mode, room.FallbackAgent, room.MaxResponders, room.SilentIfNone, now, room.ID, tid,
		).Scan(&persistedID)
	}
	if persistedID == uuid.Nil {
		if room.ID == uuid.Nil {
			room.ID = uuid.Must(uuid.NewV7())
		}
		err = tx.QueryRowContext(ctx,
			`INSERT INTO chat_rooms (id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			 ON CONFLICT (tenant_id, platform, chat_id, topic_id) DO UPDATE SET
			   mode = EXCLUDED.mode,
			   fallback_agent = EXCLUDED.fallback_agent,
			   max_responders = EXCLUDED.max_responders,
			   silent_if_none = EXCLUDED.silent_if_none,
			   updated_at = EXCLUDED.updated_at
			 RETURNING id`,
			room.ID, tid, room.Platform, room.ChatID, room.TopicID, room.Mode, room.FallbackAgent, room.MaxResponders, room.SilentIfNone, now, now,
		).Scan(&persistedID)
	}
	if err != nil {
		return err
	}
	room.ID = persistedID
	room.TenantID = tid

	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_room_members WHERE room_id = $1`, persistedID); err != nil {
		return err
	}
	for i := range room.Members {
		m := &room.Members[i]
		if m.ID == uuid.Nil {
			m.ID = uuid.Must(uuid.NewV7())
		}
		m.RoomID = persistedID
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO chat_room_members (id, room_id, channel_instance_id, agent_id, role_description, bot_username)
			 VALUES ($1, $2, $3, $4, $5, $6)`,
			m.ID, persistedID, m.ChannelInstanceID, m.AgentID, m.RoleDescription, m.BotUsername,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *PGRoomStore) DeleteRoom(ctx context.Context, id uuid.UUID) error {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM chat_rooms WHERE id = $1 AND tenant_id = $2`, id, tid)
	return err
}

func (s *PGRoomStore) ClaimDecision(ctx context.Context, d *store.RoomDecision) (bool, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return false, err
	}
	if d.ID == uuid.Nil {
		d.ID = uuid.Must(uuid.NewV7())
	}
	agentsJSON, _ := json.Marshal(d.DecidedAgents)
	if d.DecidedAgents == nil {
		agentsJSON = []byte("[]")
	}
	probsJSON, _ := json.Marshal(d.Probs)
	if d.Probs == nil {
		probsJSON = []byte("{}")
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO room_decisions (id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		 ON CONFLICT (tenant_id, platform, chat_id, message_key) DO NOTHING`,
		d.ID, tid, d.Platform, d.ChatID, d.MessageKey, d.MessageHash, agentsJSON, probsJSON, d.LatencyMS, time.Now().UTC(),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *PGRoomStore) UpdateDecision(ctx context.Context, d *store.RoomDecision) error {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return err
	}
	agentsJSON, _ := json.Marshal(d.DecidedAgents)
	if d.DecidedAgents == nil {
		agentsJSON = []byte("[]")
	}
	probsJSON, _ := json.Marshal(d.Probs)
	if d.Probs == nil {
		probsJSON = []byte("{}")
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE room_decisions SET decided_agents = $1, probs = $2, latency_ms = $3
		 WHERE tenant_id = $4 AND platform = $5 AND chat_id = $6 AND message_key = $7`,
		agentsJSON, probsJSON, d.LatencyMS, tid, d.Platform, d.ChatID, d.MessageKey,
	)
	return err
}

func (s *PGRoomStore) GetDecision(ctx context.Context, platform, chatID, messageKey string) (*store.RoomDecision, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	var d store.RoomDecision
	var agentsJSON, probsJSON []byte
	err = s.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at
		 FROM room_decisions WHERE tenant_id = $1 AND platform = $2 AND chat_id = $3 AND message_key = $4`,
		tid, platform, chatID, messageKey,
	).Scan(&d.ID, &d.TenantID, &d.Platform, &d.ChatID, &d.MessageKey, &d.MessageHash, &agentsJSON, &probsJSON, &d.LatencyMS, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(agentsJSON, &d.DecidedAgents)
	_ = json.Unmarshal(probsJSON, &d.Probs)
	return &d, nil
}

func (s *PGRoomStore) ListDecisions(ctx context.Context, limit int) ([]store.RoomDecision, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at
		 FROM room_decisions WHERE tenant_id = $1 ORDER BY created_at DESC LIMIT $2`,
		tid, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.RoomDecision
	for rows.Next() {
		var d store.RoomDecision
		var agentsJSON, probsJSON []byte
		if err := rows.Scan(&d.ID, &d.TenantID, &d.Platform, &d.ChatID, &d.MessageKey, &d.MessageHash, &agentsJSON, &probsJSON, &d.LatencyMS, &d.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(agentsJSON, &d.DecidedAgents)
		_ = json.Unmarshal(probsJSON, &d.Probs)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PGRoomStore) PurgeDecisionsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM room_decisions WHERE created_at < $1`, cutoff.UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
