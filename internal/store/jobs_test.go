package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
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
		t.Fatalf("by key: got %+v ok=%v err=%v, want id j1, kind plan, hash h1, status queued, ok=true, err nil", got, ok, err)
	}
	if _, ok, _ := db.JobByKey(ctx, "default", "k2"); ok {
		t.Error("an unknown key found a job: got ok=true, want false")
	}
	// A key names one job per person.
	if err := db.CreateJob(ctx, Job{ID: "j2", Week: 8, Days: []int{3}, IdempotencyKey: "k1"}); err == nil {
		t.Error("a second job with the same key was stored: got err nil, want an error")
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
		t.Errorf("job reason: got %+v, want code daily_budget and retry at %v", got.Reason, at)
	}
	if len(days) != 2 || days[0].Reason == nil || days[0].Reason.Code != "checks" {
		t.Errorf("days: got %+v, want 2 days and day 1 with reason code checks", days)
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
		t.Errorf("day 1 last attempt: got %v, want tried and failed", last)
	}
	if _, tried := last[2]; tried {
		t.Errorf("day 2 counted as tried: got %v, want no entry for day 2", last)
	}
}

func TestJobStepsCountPerJobAndDayAndReadInOrder(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	for _, id := range []string{"a", "b"} {
		if err := db.CreateJob(ctx, Job{ID: id, Week: 8, Days: []int{1, 2}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []struct {
		job  string
		day  int
		text string
	}{{"a", 2, "a2-1"}, {"a", 1, "a1-1"}, {"a", 2, "a2-2"}, {"b", 1, "b1-1"}, {"a", 1, "a1-2"}, {"a", 1, "a1-3"}} {
		if err := db.AddJobStep(ctx, s.job, s.day, s.text); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.JobSteps(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, s := range got {
		lines = append(lines, fmt.Sprintf("%d.%d %s", s.Day, s.N, s.Text))
		if s.At.IsZero() {
			t.Errorf("step %d.%d has no time: got zero, want a time", s.Day, s.N)
		}
	}
	want := "1.1 a1-1|1.2 a1-2|1.3 a1-3|2.1 a2-1|2.2 a2-2"
	if strings.Join(lines, "|") != want {
		t.Errorf("job a steps %v, want %s", lines, want)
	}
	other, _ := db.JobSteps(ctx, "b")
	if len(other) != 1 || other[0].N != 1 || other[0].Text != "b1-1" {
		t.Errorf("job b steps %+v, want one step 1 %q", other, "b1-1")
	}
	if none, err := db.JobSteps(ctx, "nobody"); err != nil || len(none) != 0 {
		t.Errorf("a job with no steps: got %v, err %v, want no steps, err nil", none, err)
	}
}

// Steps written at once, as two connections of the server's pool would, still
// get distinct numbers.
func TestJobStepsWrittenAtOnceAreNotLost(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if err := db.CreateJob(ctx, Job{ID: "a", Week: 8, Days: []int{1}}); err != nil {
		t.Fatal(err)
	}
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- db.AddJobStep(ctx, "a", 1, "step")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, _ := db.JobSteps(ctx, "a")
	if len(got) != n {
		t.Fatalf("%d steps stored, want %d", len(got), n)
	}
	for i, s := range got {
		if s.N != i+1 {
			t.Errorf("step %d is numbered %d, want %d", i, s.N, i+1)
		}
	}
}

func TestAJobKeepsTheKindOfWeekHeChose(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	for id, phase := range map[string]string{"build": "build", "ease": "ease", "none": ""} {
		t.Run(id, func(t *testing.T) {
			if err := db.CreateJob(ctx, Job{ID: id, Week: 8, Days: []int{1}, Phase: phase}); err != nil {
				t.Fatal(err)
			}
			if got, _, err := db.Job(ctx, id); err != nil || got.Phase != phase {
				t.Errorf("job started as %q reads back %q (err %v), want %q and err nil", phase, got.Phase, err, phase)
			}
		})
	}
	if err := db.CreateJob(ctx, Job{ID: "bad", Week: 8, Days: []int{1}, Phase: "deload"}); err == nil {
		t.Error("a job with an unknown phase was stored: got err nil, want an error")
	}
}
