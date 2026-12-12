package runguard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestTracker(t *testing.T) {
	var nilT *Tracker
	if nilT.OutwardPerformed() || !SafeToReplay(nilT) {
		t.Fatal("nil tracker must be safe")
	}
	tr := NewTracker()
	ctx := WithTracker(context.Background(), tr)
	if FromContext(ctx) != tr || FromContext(context.Background()) != nil {
		t.Fatal("context round trip")
	}
	if !SafeToReplay(tr) {
		t.Fatal("empty tracker is replay-safe")
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); tr.MarkOutward("message") }()
	}
	wg.Wait()
	if SafeToReplay(tr) || len(tr.OutwardTools()) != 20 {
		t.Fatalf("after outward: safe=%v n=%d", SafeToReplay(tr), len(tr.OutwardTools()))
	}
}

func TestAttemptError(t *testing.T) {
	boom := errors.New("boom")
	if got := AttemptError(nil, "x", nil); got != nil {
		t.Fatalf("nil err must stay nil, got %v", got)
	}
	clean := NewTracker()
	if got := AttemptError(clean, "x", boom); !errors.Is(got, boom) || errors.Is(got, ErrInterrupted) {
		t.Fatalf("no outward action: want original retryable error, got %v", got)
	}
	dirty := NewTracker()
	dirty.MarkOutward("message")
	got := AttemptError(dirty, "heartbeat", boom)
	if !errors.Is(got, ErrInterrupted) {
		t.Fatalf("outward performed: want ErrInterrupted, got %v", got)
	}
	if !strings.Contains(got.Error(), "message") || !strings.Contains(got.Error(), "heartbeat") {
		t.Fatalf("message should name source and tool: %v", got)
	}
}
