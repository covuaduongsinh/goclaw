package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/memoryguard"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type fakeRevStore struct {
	store.MemoryRevisionStore
	listed store.MemoryRevisionFilter
	revs   map[uuid.UUID]*store.MemoryRevision
}

func (f *fakeRevStore) List(_ context.Context, fl store.MemoryRevisionFilter) ([]store.MemoryRevision, error) {
	f.listed = fl
	return nil, nil
}
func (f *fakeRevStore) Get(_ context.Context, id uuid.UUID) (*store.MemoryRevision, error) {
	return f.revs[id], nil
}

type fakeUndo struct {
	gotAdmin bool
	gotUser  string
	err      error
}

func (u *fakeUndo) Undo(_ context.Context, _, _ uuid.UUID, requester string, admin bool) (*store.MemoryRevision, error) {
	u.gotAdmin, u.gotUser = admin, requester
	return &store.MemoryRevision{Path: "MEMORY.md"}, u.err
}

func newRevReq(verb string, agent uuid.UUID, rid, user string, owner bool) *http.Request {
	r := httptest.NewRequest(verb, "/v1/agents/x/memory/revisions", nil)
	r.SetPathValue("agentID", agent.String())
	if rid != "" {
		r.SetPathValue("rid", rid)
	}
	ctx := store.WithUserID(r.Context(), user)
	if owner {
		ctx = store.WithRole(ctx, "owner")
	}
	return r.WithContext(ctx)
}

func TestMemoryRevisions_ListScopesNonAdminToOwnUser(t *testing.T) {
	agent := uuid.New()
	rs := &fakeRevStore{}
	h := &MemoryHandler{revisions: rs}
	rec := httptest.NewRecorder()
	h.handleListRevisions(rec, newRevReq("GET", agent, "", "alice", false))
	if rec.Code != 200 || !rs.listed.OnlyUser || rs.listed.UserID != "alice" || rs.listed.AgentID != agent {
		t.Fatalf("non-admin filter = %+v code=%d", rs.listed, rec.Code)
	}
	var body map[string][]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["revisions"] == nil {
		t.Fatalf("body %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.handleListRevisions(rec, newRevReq("GET", agent, "", "root", true))
	if rs.listed.OnlyUser {
		t.Fatalf("owner should see all, got %+v", rs.listed)
	}
}

func TestMemoryRevisions_UndoMapsErrorsAndAdmin(t *testing.T) {
	agent, rid := uuid.New(), uuid.New()
	u := &fakeUndo{}
	h := &MemoryHandler{revisions: &fakeRevStore{}, undo: u}
	rec := httptest.NewRecorder()
	h.handleUndoRevision(rec, newRevReq("POST", agent, rid.String(), "alice", false))
	if rec.Code != 200 || u.gotAdmin || u.gotUser != "alice" {
		t.Fatalf("code=%d admin=%v user=%q", rec.Code, u.gotAdmin, u.gotUser)
	}
	for err, want := range map[error]int{
		memoryguard.ErrRevisionForbidden: 403,
		memoryguard.ErrRevisionNotFound:  404,
		memoryguard.ErrRevisionNoop:      409,
	} {
		u.err = err
		rec = httptest.NewRecorder()
		h.handleUndoRevision(rec, newRevReq("POST", agent, rid.String(), "alice", false))
		if rec.Code != want {
			t.Fatalf("%v -> %d want %d", err, rec.Code, want)
		}
	}
	rec = httptest.NewRecorder()
	h.handleUndoRevision(rec, newRevReq("POST", agent, "not-a-uuid", "alice", false))
	if rec.Code != 400 {
		t.Fatalf("bad id -> %d", rec.Code)
	}
}

func TestMemoryRevisions_GetHidesOtherUsersFromNonAdmin(t *testing.T) {
	agent, rid := uuid.New(), uuid.New()
	rs := &fakeRevStore{revs: map[uuid.UUID]*store.MemoryRevision{rid: {ID: rid, AgentID: agent, UserID: "bob", Path: "p"}}}
	h := &MemoryHandler{revisions: rs}
	rec := httptest.NewRecorder()
	h.handleGetRevision(rec, newRevReq("GET", agent, rid.String(), "alice", false))
	if rec.Code != 403 {
		t.Fatalf("alice reading bob's -> %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.handleGetRevision(rec, newRevReq("GET", agent, rid.String(), "bob", false))
	if rec.Code != 200 {
		t.Fatalf("bob reading own -> %d", rec.Code)
	}
}

func TestMemoryRevisions_NotConfiguredIs501(t *testing.T) {
	rec := httptest.NewRecorder()
	(&MemoryHandler{}).handleListRevisions(rec, newRevReq("GET", uuid.New(), "", "a", false))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("code %d", rec.Code)
	}
}
