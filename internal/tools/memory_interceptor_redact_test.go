package tools

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// The KG extraction callback receives the written text; it must never see credentials, even
// though the credentials were typed by the agent in the same write.
func TestWriteFile_KGExtractionReceivesRedactedContent(t *testing.T) {
	ms := newMockMemoryStore()
	mi := NewMemoryInterceptor(ms, "/workspace")

	var mu sync.Mutex
	var got string
	done := make(chan struct{})
	mi.SetKGExtractFunc(func(_ context.Context, _, _, content string) {
		mu.Lock()
		got = content
		mu.Unlock()
		close(done)
	})

	agentID := uuid.New()
	ctx := memCtx(agentID, "user1", "")
	res, err := mi.WriteFile(ctx, "memory/notes.md", "Wifi lớp học: mật khẩu là Matkhau2026! và SĐT cô Lan 0912345678", false)
	if err != nil || !res.Handled {
		t.Fatalf("err=%v handled=%v", err, res.Handled)
	}
	<-done

	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(got, "Matkhau2026") {
		t.Fatalf("KG extraction saw a credential: %q", got)
	}
	if !strings.Contains(got, "0912345678") {
		t.Fatalf("business data must survive: %q", got)
	}
	stored, _ := ms.GetDocument(ctx, agentID.String(), "user1", "memory/notes.md")
	if strings.Contains(stored, "Matkhau2026") {
		t.Fatalf("stored a credential: %q", stored)
	}
}
