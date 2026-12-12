//go:build sqlite || sqliteonly

package sqlitestore

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/cron/precheck"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

func TestSQLiteCron_OccurrenceExactlyOnceAndQuiet(t *testing.T) {
	cs, ctx, _ := newTestSQLiteCronStore(t)
	t.Cleanup(func() { _ = cs.db.Close() })

	every := int64(60000)
	job, err := cs.AddJob(ctx, "occ-test", store.CronSchedule{Kind: "every", EveryMS: &every}, "hi", false, "", "", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	jid := uuid.MustParse(job.ID)
	slot := time.Now().UTC().Truncate(time.Second)

	ok1, err := cs.claimOccurrence(ctx, store.MasterTenantID, jid, slot)
	if err != nil || !ok1 {
		t.Fatalf("first claim = (%v, %v), want (true, nil)", ok1, err)
	}
	ok2, err := cs.claimOccurrence(ctx, store.MasterTenantID, jid, slot)
	if err != nil || ok2 {
		t.Fatalf("second claim = (%v, %v), want (false, nil)", ok2, err)
	}
	if err := cs.completeOccurrence(ctx, jid, slot, "ran", "quiet"); err != nil {
		t.Fatal(err)
	}
	occs, total, err := cs.ListOccurrences(ctx, job.ID, 10, 0)
	if err != nil || total != 1 || len(occs) != 1 || occs[0].Status != "ran" || occs[0].Reason != "quiet" {
		t.Fatalf("ListOccurrences = %+v total=%d err=%v", occs, total, err)
	}
}

func TestSQLiteCron_PrecheckSkipsAIAndMissedCoalesces(t *testing.T) {
	cs, ctx, _ := newTestSQLiteCronStore(t)
	t.Cleanup(func() { _ = cs.db.Close() })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer srv.Close()

	every := int64(3600000) // 1h
	job, err := cs.AddJob(ctx, "precheck-test", store.CronSchedule{Kind: "every", EveryMS: &every}, "hi", false, "", "", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	spec := precheck.Spec{Type: precheck.TypeHTTPJSON, URL: srv.URL, JSONPath: "items"}
	if _, err := cs.UpdateJob(ctx, job.ID, store.CronJobPatch{PrecheckConfig: &spec}); err != nil {
		t.Fatal(err)
	}

	// Simulate ~3h downtime (3 missed ticks: -2h59m, -1h59m, -59m) → 1 catchup + 1 missed row with missed_count=2
	past := time.Now().UTC().Add(-3*time.Hour + time.Minute)
	if _, err := cs.db.ExecContext(ctx, "UPDATE cron_jobs SET next_run_at = ? WHERE id = ?", past, job.ID); err != nil {
		t.Fatal(err)
	}
	cs.baseCtx = ctx
	cs.recomputeStaleJobs()

	occs, _, err := cs.ListOccurrences(ctx, job.ID, 10, 0)
	if err != nil || len(occs) != 1 || occs[0].Status != "missed" || occs[0].MissedCount != 2 {
		t.Fatalf("expected 1 missed occurrence with count=2, got %+v err=%v", occs, err)
	}

	var aiCalls atomic.Int32
	cs.SetOnJob(func(j *store.CronJob) (*store.CronJobResult, error) {
		aiCalls.Add(1)
		return &store.CronJobResult{Content: "ok"}, nil
	})
	fresh, ok := cs.GetJob(ctx, job.ID)
	if !ok {
		t.Fatal("job not found")
	}
	jid := uuid.MustParse(job.ID)
	if !cs.claimDueJob(jid, time.Now().Add(time.Hour)) {
		t.Fatal("expected claimDueJob to succeed")
	}
	cs.executeOneJob(*fresh, func(j *store.CronJob) (*store.CronJobResult, error) {
		aiCalls.Add(1)
		return &store.CronJobResult{Content: "ok"}, nil
	}, true)

	if aiCalls.Load() != 0 {
		t.Fatalf("expected 0 AI calls when precheck returns empty, got %d", aiCalls.Load())
	}
}
