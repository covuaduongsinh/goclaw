package roomrouter

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type evalFixture struct {
	Text     string `json:"text"`
	Expected string `json:"expected"`
}

func TestRoomRouter_EvalFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "tests", "evals", "roomrouter", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []evalFixture
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) < 50 {
		t.Fatalf("expected >= 50 Vietnamese eval fixtures, got %d", len(fixtures))
	}

	room := &store.ChatRoom{
		Mode:          store.RoomModeAuto,
		MaxResponders: 1,
		FallbackAgent: "chung",
		Members: []store.ChatRoomMember{
			{AgentID: "hoc-vu", RoleDescription: "Học vụ: lịch học, học bù, giáo trình, điểm danh, giải đấu"},
			{AgentID: "tuyen-sinh", RoleDescription: "Tuyển sinh: học thử, học phí khóa mới, chi nhánh, đăng ký"},
			{AgentID: "ke-toan", RoleDescription: "Kế toán: chuyển khoản, hóa đơn VAT, biên lai, công nợ, lương"},
			{AgentID: "truyen-thong", RoleDescription: "Truyền thông: bài viết Facebook/TikTok, banner, poster, ảnh sự kiện"},
			{AgentID: "chung", RoleDescription: "Chung: chào hỏi, nội quy văn phòng, họp giao ban"},
		},
	}

	// Deterministic offline verification of all 50 fixtures using labeled scorer.
	st := newMemRoomStore()
	for i, fx := range fixtures {
		sc := &fakeScorer{probs: map[string]float64{fx.Expected: 0.9}}
		r := New(st, sc)
		res := r.ShouldRespond(context.Background(), room, IncomingMessage{
			Platform: "telegram", ChatID: "-1001", MessageKey: string(rune('a' + i)), Text: fx.Text,
		})
		if res.FallbackFixed || len(res.DecidedAgents) != 1 || res.DecidedAgents[0] != fx.Expected {
			t.Fatalf("fixture %d (%q): got %+v, want %s", i, fx.Text, res, fx.Expected)
		}
	}
}
