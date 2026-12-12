package http

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/permissions"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type privacyCapableChannel interface {
	CanReadAllGroupMessages() bool
}

// RoomRouterHandler exposes admin endpoints for multi-bot group chat room routing
// configuration and privacy-safe decision history.
type RoomRouterHandler struct {
	rooms      store.RoomStore
	tenants    store.TenantStore
	channelMgr *channels.Manager
}

func NewRoomRouterHandler(rooms store.RoomStore, tenants store.TenantStore, channelMgr *channels.Manager) *RoomRouterHandler {
	return &RoomRouterHandler{rooms: rooms, tenants: tenants, channelMgr: channelMgr}
}

func (h *RoomRouterHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/rooms", h.auth(h.handleListRooms))
	mux.HandleFunc("POST /v1/rooms", h.auth(h.handleUpsertRoom))
	mux.HandleFunc("DELETE /v1/rooms/{id}", h.auth(h.handleDeleteRoom))
	mux.HandleFunc("GET /v1/rooms/decisions", h.auth(h.handleListDecisions))
}

func (h *RoomRouterHandler) auth(next http.HandlerFunc) http.HandlerFunc {
	return requireAuth("", next)
}

func (h *RoomRouterHandler) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if isTenantAdmin(r.Context(), h.tenants) {
		return true
	}
	if store.RoleFromContext(r.Context()) == string(permissions.RoleAdmin) {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "tenant admin required"})
	return false
}

func (h *RoomRouterHandler) handleListRooms(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	rooms, err := h.rooms.ListRooms(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if rooms == nil {
		rooms = []store.ChatRoom{}
	}
	warnings := []string{}
	if h.channelMgr != nil {
		tid := store.TenantIDFromContext(r.Context())
		for _, name := range h.channelMgr.GetEnabledChannels() {
			if ctid, ok := h.channelMgr.ChannelTenantID(name); ok && tid != uuid.Nil && ctid != tid {
				continue
			}
			ch, ok := h.channelMgr.GetChannel(name)
			if !ok {
				continue
			}
			if pc, ok := ch.(privacyCapableChannel); ok && !pc.CanReadAllGroupMessages() {
				warnings = append(warnings, name)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rooms":                   rooms,
		"telegramPrivacyWarnings": warnings,
	})
}

func (h *RoomRouterHandler) handleUpsertRoom(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	var body struct {
		ID            string                 `json:"id"`
		Platform      string                 `json:"platform"`
		ChatID        string                 `json:"chatId"`
		TopicID       string                 `json:"topicId"`
		Mode          string                 `json:"mode"`
		FallbackAgent string                 `json:"fallbackAgent"`
		MaxResponders int                    `json:"maxResponders"`
		SilentIfNone  bool                   `json:"silentIfNone"`
		Members       []store.ChatRoomMember `json:"members"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	platform := strings.TrimSpace(body.Platform)
	chatID := strings.TrimSpace(body.ChatID)
	if platform == "" || chatID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "platform and chatId are required"})
		return
	}
	mode := strings.TrimSpace(body.Mode)
	if mode == "" {
		mode = store.RoomModeFixed
	}
	if mode != store.RoomModeFixed && mode != store.RoomModeAuto {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be 'fixed' or 'auto'"})
		return
	}
	maxResp := body.MaxResponders
	if maxResp < 1 {
		maxResp = 1
	}
	room := store.ChatRoom{
		Platform:      platform,
		ChatID:        chatID,
		TopicID:       strings.TrimSpace(body.TopicID),
		Mode:          mode,
		FallbackAgent: strings.TrimSpace(body.FallbackAgent),
		MaxResponders: maxResp,
		SilentIfNone:  body.SilentIfNone,
		Members:       body.Members,
	}
	if tid := store.TenantIDFromContext(r.Context()); tid != uuid.Nil {
		room.TenantID = tid
	}
	if body.ID != "" {
		if parsed, err := uuid.Parse(body.ID); err == nil {
			room.ID = parsed
		}
	}
	if err := h.rooms.UpsertRoom(r.Context(), &room); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"room": room})
}

func (h *RoomRouterHandler) handleDeleteRoom(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid room id"})
		return
	}
	if err := h.rooms.DeleteRoom(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *RoomRouterHandler) handleListDecisions(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			if v > 200 {
				v = 200
			}
			limit = v
		}
	}
	decisions, err := h.rooms.ListDecisions(r.Context(), limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if decisions == nil {
		decisions = []store.RoomDecision{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"decisions": decisions})
}
