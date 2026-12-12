//go:build sqlite || sqliteonly

package sqlitestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type SQLiteRoomStore struct {
	db      *sql.DB
	writeMu sync.Mutex
}

func NewSQLiteRoomStore(db *sql.DB) *SQLiteRoomStore {
	return &SQLiteRoomStore{db: db}
}

func tenantForRoom(ctx context.Context) (uuid.UUID, error) {
	tid := store.TenantIDFromContext(ctx)
	if tid == uuid.Nil {
		return uuid.Nil, fmt.Errorf("tenant_id required")
	}
	return tid, nil
}

func (s *SQLiteRoomStore) ListRooms(ctx context.Context) ([]store.ChatRoom, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at
		 FROM chat_rooms WHERE tenant_id = ? ORDER BY created_at DESC`, tid.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rooms []store.ChatRoom
	for rows.Next() {
		var r store.ChatRoom
		var idStr, tidStr, createdStr, updatedStr string
		var silentInt int
		if err := rows.Scan(&idStr, &tidStr, &r.Platform, &r.ChatID, &r.TopicID, &r.Mode, &r.FallbackAgent, &r.MaxResponders, &silentInt, &createdStr, &updatedStr); err != nil {
			return nil, err
		}
		r.ID, _ = uuid.Parse(idStr)
		r.TenantID, _ = uuid.Parse(tidStr)
		r.SilentIfNone = silentInt != 0
		r.CreatedAt = parseFlexTime(createdStr)
		r.UpdatedAt = parseFlexTime(updatedStr)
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

func (s *SQLiteRoomStore) listMembers(ctx context.Context, roomID uuid.UUID) ([]store.ChatRoomMember, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, room_id, channel_instance_id, agent_id, role_description, bot_username
		 FROM chat_room_members WHERE room_id = ? ORDER BY channel_instance_id ASC`, roomID.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.ChatRoomMember
	for rows.Next() {
		var m store.ChatRoomMember
		var idStr, ridStr string
		if err := rows.Scan(&idStr, &ridStr, &m.ChannelInstanceID, &m.AgentID, &m.RoleDescription, &m.BotUsername); err != nil {
			return nil, err
		}
		m.ID, _ = uuid.Parse(idStr)
		m.RoomID, _ = uuid.Parse(ridStr)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *SQLiteRoomStore) GetRoomByTarget(ctx context.Context, platform, chatID, topicID string) (*store.ChatRoom, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	var r store.ChatRoom
	var idStr, tidStr, createdStr, updatedStr string
	var silentInt int
	err = s.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at
		 FROM chat_rooms WHERE tenant_id = ? AND platform = ? AND chat_id = ? AND topic_id = ?`,
		tid.String(), platform, chatID, topicID,
	).Scan(&idStr, &tidStr, &r.Platform, &r.ChatID, &r.TopicID, &r.Mode, &r.FallbackAgent, &r.MaxResponders, &silentInt, &createdStr, &updatedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.ID, _ = uuid.Parse(idStr)
	r.TenantID, _ = uuid.Parse(tidStr)
	r.SilentIfNone = silentInt != 0
	r.CreatedAt = parseFlexTime(createdStr)
	r.UpdatedAt = parseFlexTime(updatedStr)
	r.Members, err = s.listMembers(ctx, r.ID)
	return &r, err
}

func (s *SQLiteRoomStore) UpsertRoom(ctx context.Context, room *store.ChatRoom) error {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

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
	silentInt := 0
	if room.SilentIfNone {
		silentInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	updatedByID := false
	if room.ID != uuid.Nil {
		res, uerr := tx.ExecContext(ctx,
			`UPDATE chat_rooms SET platform=?, chat_id=?, topic_id=?, mode=?, fallback_agent=?, max_responders=?, silent_if_none=?, updated_at=?
			 WHERE id=? AND tenant_id=?`,
			room.Platform, room.ChatID, room.TopicID, room.Mode, room.FallbackAgent, room.MaxResponders, silentInt, now, room.ID.String(), tid.String(),
		)
		if uerr != nil {
			return uerr
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updatedByID = true
		}
	}
	if !updatedByID {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO chat_rooms (id, tenant_id, platform, chat_id, topic_id, mode, fallback_agent, max_responders, silent_if_none, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (tenant_id, platform, chat_id, topic_id) DO UPDATE SET
			   mode = excluded.mode,
			   fallback_agent = excluded.fallback_agent,
			   max_responders = excluded.max_responders,
			   silent_if_none = excluded.silent_if_none,
			   updated_at = excluded.updated_at`,
			room.ID.String(), tid.String(), room.Platform, room.ChatID, room.TopicID, room.Mode, room.FallbackAgent, room.MaxResponders, silentInt, now, now,
		)
		if err != nil {
			return err
		}
	}
	var idStr string
	if err := tx.QueryRowContext(ctx,
		`SELECT id FROM chat_rooms WHERE tenant_id = ? AND platform = ? AND chat_id = ? AND topic_id = ?`,
		tid.String(), room.Platform, room.ChatID, room.TopicID,
	).Scan(&idStr); err != nil {
		return err
	}
	persistedID, _ := uuid.Parse(idStr)
	room.ID = persistedID
	room.TenantID = tid

	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_room_members WHERE room_id = ?`, idStr); err != nil {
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
			 VALUES (?, ?, ?, ?, ?, ?)`,
			m.ID.String(), idStr, m.ChannelInstanceID, m.AgentID, m.RoleDescription, m.BotUsername,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteRoomStore) DeleteRoom(ctx context.Context, id uuid.UUID) error {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx, `DELETE FROM chat_rooms WHERE id = ? AND tenant_id = ?`, id.String(), tid.String())
	return err
}

func (s *SQLiteRoomStore) ClaimDecision(ctx context.Context, d *store.RoomDecision) (bool, error) {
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
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO room_decisions (id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (tenant_id, platform, chat_id, message_key) DO NOTHING`,
		d.ID.String(), tid.String(), d.Platform, d.ChatID, d.MessageKey, d.MessageHash, string(agentsJSON), string(probsJSON), d.LatencyMS, time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLiteRoomStore) UpdateDecision(ctx context.Context, d *store.RoomDecision) error {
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
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx,
		`UPDATE room_decisions SET decided_agents = ?, probs = ?, latency_ms = ?
		 WHERE tenant_id = ? AND platform = ? AND chat_id = ? AND message_key = ?`,
		string(agentsJSON), string(probsJSON), d.LatencyMS, tid.String(), d.Platform, d.ChatID, d.MessageKey,
	)
	return err
}

func (s *SQLiteRoomStore) GetDecision(ctx context.Context, platform, chatID, messageKey string) (*store.RoomDecision, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	var d store.RoomDecision
	var idStr, tidStr, agentsJSON, probsJSON, createdStr string
	err = s.db.QueryRowContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at
		 FROM room_decisions WHERE tenant_id = ? AND platform = ? AND chat_id = ? AND message_key = ?`,
		tid.String(), platform, chatID, messageKey,
	).Scan(&idStr, &tidStr, &d.Platform, &d.ChatID, &d.MessageKey, &d.MessageHash, &agentsJSON, &probsJSON, &d.LatencyMS, &createdStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.ID, _ = uuid.Parse(idStr)
	d.TenantID, _ = uuid.Parse(tidStr)
	d.CreatedAt = parseFlexTime(createdStr)
	_ = json.Unmarshal([]byte(agentsJSON), &d.DecidedAgents)
	_ = json.Unmarshal([]byte(probsJSON), &d.Probs)
	return &d, nil
}

func (s *SQLiteRoomStore) ListDecisions(ctx context.Context, limit int) ([]store.RoomDecision, error) {
	tid, err := tenantForRoom(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, tenant_id, platform, chat_id, message_key, message_hash, decided_agents, probs, latency_ms, created_at
		 FROM room_decisions WHERE tenant_id = ? ORDER BY created_at DESC LIMIT ?`,
		tid.String(), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []store.RoomDecision
	for rows.Next() {
		var d store.RoomDecision
		var idStr, tidStr, agentsJSON, probsJSON, createdStr string
		if err := rows.Scan(&idStr, &tidStr, &d.Platform, &d.ChatID, &d.MessageKey, &d.MessageHash, &agentsJSON, &probsJSON, &d.LatencyMS, &createdStr); err != nil {
			return nil, err
		}
		d.ID, _ = uuid.Parse(idStr)
		d.TenantID, _ = uuid.Parse(tidStr)
		d.CreatedAt = parseFlexTime(createdStr)
		_ = json.Unmarshal([]byte(agentsJSON), &d.DecidedAgents)
		_ = json.Unmarshal([]byte(probsJSON), &d.Probs)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLiteRoomStore) PurgeDecisionsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM room_decisions WHERE created_at < ?`, cutoff.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
