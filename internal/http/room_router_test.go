package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type memRoomStore struct {
	rooms     []store.ChatRoom
	decisions []store.RoomDecision
}

func (m *memRoomStore) ListRooms(ctx context.Context) ([]store.ChatRoom, error) {
	return m.rooms, nil
}
func (m *memRoomStore) GetRoomByTarget(ctx context.Context, platform, chatID, topicID string) (*store.ChatRoom, error) {
	return nil, nil
}
func (m *memRoomStore) UpsertRoom(ctx context.Context, room *store.ChatRoom) error {
	if room.ID == uuid.Nil {
		room.ID = uuid.New()
	}
	m.rooms = append(m.rooms, *room)
	return nil
}
func (m *memRoomStore) DeleteRoom(ctx context.Context, id uuid.UUID) error {
	for i, r := range m.rooms {
		if r.ID == id {
			m.rooms = append(m.rooms[:i], m.rooms[i+1:]...)
			break
		}
	}
	return nil
}
func (m *memRoomStore) ClaimDecision(ctx context.Context, d *store.RoomDecision) (bool, error) {
	return true, nil
}
func (m *memRoomStore) UpdateDecision(ctx context.Context, d *store.RoomDecision) error { return nil }
func (m *memRoomStore) GetDecision(ctx context.Context, platform, chatID, messageKey string) (*store.RoomDecision, error) {
	return nil, nil
}
func (m *memRoomStore) ListDecisions(ctx context.Context, limit int) ([]store.RoomDecision, error) {
	return m.decisions, nil
}
func (m *memRoomStore) PurgeDecisionsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	return 0, nil
}

func TestRoomRouterHandler_CRUDAndAuth(t *testing.T) {
	st := &memRoomStore{
		decisions: []store.RoomDecision{{
			ID:            uuid.New(),
			Platform:      "telegram",
			ChatID:        "-1001",
			MessageKey:    "42",
			DecidedAgents: []string{"ke-toan"},
			Probs:         map[string]float64{"ke-toan": 0.9},
			LatencyMS:     120,
		}},
	}
	h := NewRoomRouterHandler(st, nil, nil)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	// Viewer is rejected with 403 by requireAdmin.
	req := httptest.NewRequest(http.MethodGet, "/v1/rooms", nil)
	req = req.WithContext(store.WithRole(req.Context(), string(permissions.RoleViewer)))
	rec := httptest.NewRecorder()
	h.handleListRooms(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer, got %d", rec.Code)
	}

	// Admin creates room.
	body, _ := json.Marshal(map[string]any{
		"platform":      "telegram",
		"chatId":        "-1001",
		"mode":          "auto",
		"maxResponders": 1,
		"members": []map[string]any{
			{"channelInstanceId": "tg-kt", "agentId": "ke-toan", "roleDescription": "Hoc phi va hoa don"},
		},
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/rooms", bytes.NewReader(body))
	req = req.WithContext(store.WithRole(req.Context(), string(permissions.RoleAdmin)))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on upsert, got %d: %s", rec.Code, rec.Body.String())
	}

	// List rooms returns the created room.
	req = httptest.NewRequest(http.MethodGet, "/v1/rooms", nil)
	req = req.WithContext(store.WithRole(req.Context(), string(permissions.RoleAdmin)))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on list, got %d", rec.Code)
	}
	var listResp struct {
		Rooms []store.ChatRoom `json:"rooms"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil || len(listResp.Rooms) != 1 {
		t.Fatalf("unexpected list response: %s", rec.Body.String())
	}

	// Decisions endpoint.
	req = httptest.NewRequest(http.MethodGet, "/v1/rooms/decisions", nil)
	req = req.WithContext(store.WithRole(req.Context(), string(permissions.RoleAdmin)))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on decisions, got %d", rec.Code)
	}

	// Delete room.
	req = httptest.NewRequest(http.MethodDelete, "/v1/rooms/"+listResp.Rooms[0].ID.String(), nil)
	req = req.WithContext(store.WithRole(req.Context(), string(permissions.RoleAdmin)))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", rec.Code)
	}
}
