package store

import (
	"context"
	"testing"
	"time"
)

func TestJobsKeepTheirKeyAndReasons(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	j := Job{ID: "j1", Week: 8, Days: []int{1, 2}, IdempotencyKey: "k1", RequestHash: "h1"}
	if err := db.CreateJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.JobByKey(ctx, "default", "k1")
	if err != nil || !ok || got.ID != "j1" || got.Kind != "plan" || got.RequestHash != "h1" || got.Status != "queued" {
		t.Fatalf("by key: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := db.JobByKey(ctx, "default", "k2"); ok {
		t.Error("an unknown key found a job")
	}
	// A key names one job per person.
	if err := db.CreateJob(ctx, Job{ID: "j2", Week: 8, Days: []int{3}, IdempotencyKey: "k1"}); err == nil {
		t.Error("a second job with the same key was stored")
	}
	// Jobs without a key do not collide.
	for _, id := range []string{"j3", "j4"} {
		if err := db.CreateJob(ctx, Job{ID: id, Week: 8, Days: []int{3}}); err != nil {
			t.Fatal(err)
		}
	}

	at := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	r := &Reason{Code: "daily_budget", Text: "used up", RetryAt: &at}
	if err := db.SetJob(ctx, "j1", "failed", 900, "budget", r); err != nil {
		t.Fatal(err)
	}
	if err := db.PutJobDay(ctx, "j1", 8, JobDay{Day: 1, Tokens: 900, Error: "x", Reason: &Reason{Code: "checks", Text: "kept failing"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutJobDay(ctx, "j1", 8, JobDay{Day: 2, Error: "logged", Reason: &Reason{Code: SkippedForLogs, Text: "left"}}); err != nil {
		t.Fatal(err)
	}
	got, days, err := db.Job(ctx, "j1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Reason == nil || got.Reason.Code != "daily_budget" || got.Reason.RetryAt == nil || !got.Reason.RetryAt.Equal(at) {
		t.Errorf("job reason: %+v", got.Reason)
	}
	if len(days) != 2 || days[0].Reason == nil || days[0].Reason.Code != "checks" {
		t.Errorf("days: %+v", days)
	}

	// A day left alone for its logs is not an attempt to plan it.
	since := time.Now().Add(-time.Hour)
	n1, _ := db.Attempts(ctx, "default", 8, 1, since)
	n2, _ := db.Attempts(ctx, "default", 8, 2, since)
	if n1 != 1 || n2 != 0 {
		t.Errorf("attempts: day 1 %d, day 2 %d; want 1 and 0", n1, n2)
	}
	last, err := db.LastAttempts(ctx, "default", 8)
	if err != nil {
		t.Fatal(err)
	}
	if ok, tried := last[1]; !tried || ok {
		t.Errorf("day 1 last attempt: %v", last)
	}
	if _, tried := last[2]; tried {
		t.Errorf("day 2 counted as tried: %v", last)
	}
}
