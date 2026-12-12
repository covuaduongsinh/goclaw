package cron

import (
	"testing"
	"time"
)

func TestIsQuietOutput(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{`{"quiet": true}`, true},
		{"  \n{\"quiet\":true}\n ", true},
		{`{"quiet": false}`, false},
		{`hello world`, false},
		{`{"quiet": "yes"}`, false},
	}
	for _, tc := range cases {
		if got := IsQuietOutput(tc.in); got != tc.want {
			t.Errorf("IsQuietOutput(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestBackoffDelay(t *testing.T) {
	if d := BackoffDelay(0); d != 0 {
		t.Fatalf("BackoffDelay(0) = %v, want 0", d)
	}
	d1 := BackoffDelay(1)
	if d1 < 12*time.Minute || d1 > 18*time.Minute {
		t.Fatalf("BackoffDelay(1) = %v, want ~15m", d1)
	}
	d10 := BackoffDelay(10)
	if d10 < 3*time.Hour || d10 > 5*time.Hour {
		t.Fatalf("BackoffDelay(10) = %v, want capped ~4h", d10)
	}
}

func TestComputeMissedCatchup(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	hourly := func(after time.Time) *time.Time {
		n := after.Add(time.Hour)
		return &n
	}

	// 3 missed ticks: 09:00, 10:00, 11:00 (latest is 1h ago <= 12h)
	res := ComputeMissedCatchup(now.Add(-3*time.Hour), now, 12*time.Hour, hourly)
	if res.CatchupAt == nil || !res.CatchupAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("CatchupAt = %v, want %v", res.CatchupAt, now.Add(-time.Hour))
	}
	if res.MissedCount != 2 {
		t.Fatalf("MissedCount = %d, want 2", res.MissedCount)
	}

	// All missed ticks older than 12h: 20h ago .. 13h ago
	resOld := ComputeMissedCatchup(now.Add(-20*time.Hour), now, 12*time.Hour, func(after time.Time) *time.Time {
		n := after.Add(time.Hour)
		if n.After(now.Add(-13 * time.Hour)) {
			return nil
		}
		return &n
	})
	if resOld.CatchupAt != nil {
		t.Fatalf("expected nil CatchupAt for old ticks, got %v", resOld.CatchupAt)
	}
	if resOld.MissedCount != 8 {
		t.Fatalf("MissedCount = %d, want 8", resOld.MissedCount)
	}
}
