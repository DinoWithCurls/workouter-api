package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"workouter-api/internal/agent"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
)

// validDay is a lat pulldown day the checks accept, on its own and when the
// week holds nothing heavier.
var validDay = pulldownAt(20, "")

func pulldownAt(kg float64, extra string) string {
	return fmt.Sprintf(`{"exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"12-15","targetWeightKg":%v,"implement":"pin_stack"%s}]}`, kg, extra)
}

// reply is one answer of the fake model. The zero value submits validDay and
// reports 100 tokens.
type reply struct {
	args   string // the submit_day arguments; empty is validDay
	err    error
	tokens int
	// before runs as the call starts: to cancel the context, or to change the
	// store while the job waits for the model.
	before func()
}

// submitter is a model that answers from a script and records what it was
// sent. Like the real client it gives up on a context that is already done.
type submitter struct {
	sent    []groq.Chat
	replies []reply // the nth call gets replies[n]; calls past the end get the zero reply
}

func (s *submitter) Complete(ctx context.Context, c groq.Chat) (groq.Completion, groq.RateLimits, error) {
	var r reply
	if n := len(s.sent); n < len(s.replies) {
		r = s.replies[n]
	}
	s.sent = append(s.sent, c)
	if err := ctx.Err(); err != nil {
		return groq.Completion{}, groq.RateLimits{}, err
	}
	if r.before != nil {
		r.before()
	}
	if r.err != nil {
		return groq.Completion{}, groq.RateLimits{}, r.err
	}
	if r.args == "" {
		r.args = validDay
	}
	if r.tokens == 0 {
		r.tokens = 100
	}
	call := groq.ToolCall{ID: "c1", Type: "function"}
	call.Function.Name = "submit_day"
	call.Function.Arguments = r.args
	return groq.Completion{ToolCalls: []groq.ToolCall{call}, Usage: groq.Usage{TotalTokens: r.tokens}}, groq.RateLimits{}, nil
}

// plannerDB is a store with one movement, one machine and a week of one pull
// day, or of one day per split entry given.
func plannerDB(t *testing.T, split ...string) *store.DB {
	t.Helper()
	if len(split) == 0 {
		split = []string{"pull"}
	}
	days, _ := json.Marshal(split)
	pool := testdb.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO implements (id, label, basis, rungs, beyond_step) VALUES ('pin_stack', 'Pin stack', 'stack', '{5,10,15,20,25,30}', 5)`,
		`INSERT INTO movements (id, muscle, name, implements) VALUES ('lat_pulldown', 'back', 'Lat Pulldown', '{pin_stack}')`,
		fmt.Sprintf(`INSERT INTO person (id, profile) VALUES ('default', '{"schedule":{"daysPerWeek":%d,"split":%s,"sessionBudget":{"weekday":{"Exercises":1},"saturday":{"Exercises":1}}}}')`, len(split), days),
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return store.New(pool)
}

func storedPhase(t *testing.T, db *store.DB, week int) string {
	t.Helper()
	raw, _, err := db.WeekDoc(context.Background(), week, "plan")
	if err != nil {
		t.Fatal(err)
	}
	var p model.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p.Phase
}

func TestALighterWeekIsPlannedAsOneAndRecordedAsOne(t *testing.T) {
	db, ctx := plannerDB(t), context.Background()
	llm := &submitter{}
	p := &AgentPlanner{DB: db, Rules: []byte("RULES"), LLM: llm, MaxOut: 2000}

	// Week 1 has no history, so it is a first week whatever was asked; a movement
	// trained in week 1 makes the weeks after it ordinary ones.
	for _, c := range []struct {
		week  int
		phase string
		want  string
		line  string // what the day's context says about the week's kind, "" for nothing
	}{{1, "ease", "ease", "FIRST WEEK"}, {2, "", "build", ""}, {3, "build", "build", ""}, {4, "ease", "ease", "LIGHTER WEEK"}} {
		llm.sent = nil
		if c.week == 2 {
			if _, err := db.Conn.Exec(ctx, `INSERT INTO week_digests (week, movement_id, carried_load_kg, reps) VALUES (1, 'lat_pulldown', 20, '{12,12,12}')`); err != nil {
				t.Fatal(err)
			}
		}
		j := store.Job{ID: fmt.Sprint("j", c.week), Week: c.week, Days: []int{1}, Phase: c.phase}
		if err := db.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Run(ctx, j, nil); err != nil {
			t.Fatalf("week %d: Run returned %v, want nil", c.week, err)
		}
		if got := storedPhase(t, db, c.week); got != c.want {
			t.Errorf("week %d chosen %q: plan phase %q, want %q", c.week, c.phase, got, c.want)
		}
		if len(llm.sent) == 0 {
			t.Fatalf("week %d: the model was never asked, want at least one call", c.week)
		}
		ctxText := llm.sent[0].Messages[1].Content
		for _, line := range []string{"FIRST WEEK", "LIGHTER WEEK"} {
			if got := strings.Contains(ctxText, line); got != (line == c.line) {
				t.Errorf("week %d chosen %q: the day says %q = %v, want %v", c.week, c.phase, line, got, line == c.line)
			}
		}
	}
}

// testWeek is the week the harness tests plan, with a week of history before it.
const testWeek = 2

// maxOut is the room the planners in these tests leave for a reply.
const maxOut = 2000

func newPlanner(db *store.DB, llm agent.Completer) *AgentPlanner {
	return &AgentPlanner{DB: db, Rules: []byte("RULES"), LLM: llm, MaxOut: maxOut}
}

// withHistory gives the weeks after week 1 a movement trained, so none of them
// is a first week.
func withHistory(t *testing.T, db *store.DB) {
	t.Helper()
	if _, err := db.Conn.Exec(context.Background(), `INSERT INTO week_digests (week, movement_id, carried_load_kg, reps) VALUES (1, 'lat_pulldown', 20, '{12,12,12}')`); err != nil {
		t.Fatal(err)
	}
}

func pulldownDay(day int, kg float64, rest int) model.PlanDay {
	return model.PlanDay{DayNumber: day, Label: "Pull", Exercises: []model.PlanExercise{
		{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: &kg, Implement: "pin_stack", RestSeconds: rest}}}
}

// putWeekDoc stores a week's document as it is, whatever it holds.
func putWeekDoc(t *testing.T, db *store.DB, week int, kind, source string, doc any) {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn.Exec(context.Background(), `INSERT INTO weeks (week, kind, source, doc) VALUES ($1, $2, $3, $4::jsonb)`, week, kind, source, string(raw)); err != nil {
		t.Fatal(err)
	}
}

func putPlan(t *testing.T, db *store.DB, week int, source string, days ...model.PlanDay) {
	t.Helper()
	putWeekDoc(t, db, week, "plan", source, model.Plan{Week: week, Days: days})
}

// putSets logs one set on a day of a week, which makes the day trained.
func putSets(t *testing.T, db *store.DB, week, day int, kg float64) {
	t.Helper()
	doc := fmt.Sprintf(`{"dayNumber":%d,"exercises":[{"patternId":"lat_pulldown","setsLogged":[{"reps":10,"weightKg":%v}]}]}`, day, kg)
	if _, _, err := db.PutDayLog(context.Background(), week, day, []byte(doc), ""); err != nil {
		t.Fatal(err)
	}
}

// spendToday records tokens an earlier job spent today.
func spendToday(t *testing.T, db *store.DB, tokens int) {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateJob(ctx, store.Job{ID: "earlier", PersonID: PersonID, Week: testWeek, Days: []int{1}}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutJobDay(ctx, "earlier", testWeek, store.JobDay{Day: 1, Tokens: tokens}); err != nil {
		t.Fatal(err)
	}
}

// turnCost is the most a day's first turn can take, which is what the agent's
// cap check weighs: the request as sent plus the room left for the reply.
func turnCost(t *testing.T, db *store.DB) int {
	t.Helper()
	c, err := dayctx.Source{Rules: []byte("RULES"), DB: db}.Load(context.Background(), PersonID, testWeek)
	if err != nil {
		t.Fatal(err)
	}
	sent, left, err := agent.FirstTurn(c, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sent + min(maxOut, left)
}

// ran is what Run returned and what the store holds after it.
type ran struct {
	spent int
	err   error
	days  map[int]store.JobDay
	steps map[int][]string
}

// runJob runs a job of testWeek, as the person's, unless it names a week.
func runJob(t *testing.T, ctx context.Context, p *AgentPlanner, j store.Job, done map[int]bool) ran {
	t.Helper()
	bg := context.Background()
	j.ID, j.PersonID = "job", PersonID
	if j.Week == 0 {
		j.Week = testWeek
	}
	if j.Days == nil {
		j.Days = []int{1}
	}
	if err := p.DB.CreateJob(bg, j); err != nil {
		t.Fatal(err)
	}
	r := ran{days: map[int]store.JobDay{}, steps: map[int][]string{}}
	r.spent, r.err = p.Run(ctx, j, done)
	_, days, err := p.DB.Job(bg, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, d := range days {
		r.days[d.Day] = d
		sum += d.Tokens
	}
	steps, err := p.DB.JobSteps(bg, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		r.steps[s.Day] = append(r.steps[s.Day], s.Text)
	}
	// Whatever stopped the job, what it reports spending is what its days hold.
	if r.spent != sum {
		t.Errorf("Run reports %d tokens spent, want the %d the job's days hold", r.spent, sum)
	}
	return r
}

// storedPlan is the week's plan by day, nil when the week has none.
func storedPlan(t *testing.T, db *store.DB, week int) map[int]model.PlanDay {
	t.Helper()
	raw, _, err := db.WeekDoc(context.Background(), week, "plan")
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var p model.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	days := map[int]model.PlanDay{}
	for _, d := range p.Days {
		days[d.DayNumber] = d
	}
	return days
}

// dayText is the facts the nth request opened with.
func dayText(llm *submitter, n int) string { return llm.sent[n].Messages[1].Content }

func wantCalls(t *testing.T, llm *submitter, n int) {
	t.Helper()
	if len(llm.sent) != n {
		t.Fatalf("the model was asked %d times, want %d", len(llm.sent), n)
	}
}

func wantReason(t *testing.T, r ran, day int, code string) {
	t.Helper()
	x, ok := r.days[day]
	if !ok {
		t.Fatalf("day %d has no job day, want one", day)
	}
	if x.Accepted || x.Reason == nil || x.Reason.Code != code {
		t.Fatalf("day %d: accepted %v, reason %+v, want a %s refusal", day, x.Accepted, x.Reason, code)
	}
}

// wantStopped checks that a day that did not pass says why, in the words the
// person is shown, as the last line of its steps.
func wantStopped(t *testing.T, r ran, day int) {
	t.Helper()
	steps := r.steps[day]
	want := "Stopped: " + r.days[day].Reason.Text
	if len(steps) == 0 || steps[len(steps)-1] != want {
		t.Errorf("day %d steps %q, want them to end with %q", day, steps, want)
	}
}

func TestADayAlreadyDoneIsNotPlanned(t *testing.T) {
	db, llm := plannerDB(t, "pull", "pull"), &submitter{}
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, map[int]bool{1: true})
	if r.err != nil {
		t.Fatal(r.err)
	}
	wantCalls(t, llm, 1)
	if _, ok := r.days[1]; ok {
		t.Error("day 1 was done and still has a job day: want none")
	}
	if !r.days[2].Accepted {
		t.Errorf("day 2: got %+v, want it accepted", r.days[2])
	}
}

func TestTheDaysOfAStoredPlanAreDecidedExceptTheJobsOwn(t *testing.T) {
	for _, c := range []struct {
		name string
		day  int
		want string
	}{
		{"another day of the plan", 2, "Already decided, same day type, day 1: lat_pulldown 3x12-15 25@pin_stack"},
		{"the day being planned again", 1, "No other day of this week is decided yet."},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, llm := plannerDB(t, "pull", "pull"), &submitter{}
			withHistory(t, db)
			putPlan(t, db, testWeek, "generated", pulldownDay(1, 25, 0))
			r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{c.day}}, nil)
			if r.err != nil {
				t.Fatal(r.err)
			}
			if got := dayText(llm, 0); !strings.Contains(got, c.want) {
				t.Errorf("the day says:\n%s\nwant %q", got, c.want)
			}
		})
	}
}

func TestATrainedDayReachesTheModelAsTrained(t *testing.T) {
	db, llm := plannerDB(t, "pull", "pull"), &submitter{}
	withHistory(t, db)
	putSets(t, db, testWeek, 1, 25)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got, want := dayText(llm, 0), "Trained, same day type, day 1: lat_pulldown 1x10 25"; !strings.Contains(got, want) {
		t.Errorf("the day says:\n%s\nwant %q", got, want)
	}
}

func TestADayAcceptedEarlierInTheJobIsDecidedForTheNext(t *testing.T) {
	db, llm := plannerDB(t, "pull", "pull"), &submitter{}
	withHistory(t, db)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !r.days[1].Accepted {
		t.Fatalf("day 1: got %+v, want it accepted", r.days[1])
	}
	if got := dayText(llm, 0); !strings.Contains(got, "No other day of this week is decided yet.") {
		t.Errorf("day 1 says:\n%s\nwant %q", got, "No other day of this week is decided yet.")
	}
	if got := dayText(llm, 1); !strings.Contains(got, "Already decided, same day type, day 1:") {
		t.Errorf("day 2 says:\n%s\nwant %q", got, "Already decided, same day type, day 1:")
	}
}

func TestAPlanThatIsNeverReplannedTakesNoDay(t *testing.T) {
	for _, source := range []string{"migrated", "pasted"} {
		t.Run(source, func(t *testing.T) {
			db, llm := plannerDB(t, "pull", "pull", "pull"), &submitter{}
			withHistory(t, db)
			putPlan(t, db, testWeek, source, pulldownDay(1, 25, 0), pulldownDay(2, 25, 0))
			// The plan is not read, but the log still is.
			putSets(t, db, testWeek, 3, 25)
			before, _, err := db.WeekDoc(context.Background(), testWeek, "plan")
			if err != nil {
				t.Fatal(err)
			}
			r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
			if r.err != nil {
				t.Fatal(r.err)
			}
			// The job carries on past a day it could not store, and a day it
			// could not store is not decided for the next.
			wantCalls(t, llm, 2)
			for i := range llm.sent {
				if got := dayText(llm, i); !strings.Contains(got, "Trained, same day type, day 3:") || strings.Contains(got, "Already decided") {
					t.Errorf("day %d says:\n%s\nwant %q and no %q", i+1, got, "Trained, same day type, day 3:", "Already decided")
				}
			}
			for _, day := range []int{1, 2} {
				wantReason(t, r, day, "not_stored")
				wantStopped(t, r, day)
				if len(r.days[day].Doc) == 0 {
					t.Errorf("day %d: the plan that passed the checks was not kept: got an empty Doc, want it kept", day)
				}
			}
			if after, _, _ := db.WeekDoc(context.Background(), testWeek, "plan"); string(after) != string(before) {
				t.Errorf("the plan changed:\n%s\nwant it unchanged:\n%s", after, before)
			}
		})
	}
}

func TestABacktestReadsNothingOfTheWeekAndWritesNothingToIt(t *testing.T) {
	for _, withPlan := range []bool{false, true} {
		t.Run(fmt.Sprint("plan stored ", withPlan), func(t *testing.T) {
			db, llm := plannerDB(t, "pull", "pull"), &submitter{}
			withHistory(t, db)
			putSets(t, db, testWeek, 1, 25)
			var before json.RawMessage
			if withPlan {
				putPlan(t, db, testWeek, "generated", pulldownDay(2, 25, 0))
				before, _, _ = db.WeekDoc(context.Background(), testWeek, "plan")
			}
			r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1}, Backtest: true}, nil)
			if r.err != nil {
				t.Fatal(r.err)
			}
			// Day 1 has sets in the log and is planned all the same.
			wantCalls(t, llm, 1)
			if got := dayText(llm, 0); !strings.Contains(got, "No other day of this week is decided yet.") {
				t.Errorf("the day says:\n%s\nwant %q", got, "No other day of this week is decided yet.")
			}
			if x := r.days[1]; !x.Accepted || len(x.Doc) == 0 {
				t.Errorf("day 1: got %+v, want it accepted with a Doc", x)
			}
			after, _, err := db.WeekDoc(context.Background(), testWeek, "plan")
			switch {
			case withPlan && string(after) != string(before):
				t.Errorf("the plan changed:\n%s\nwant it unchanged:\n%s", after, before)
			case !withPlan && !errors.Is(err, store.ErrNotFound):
				t.Errorf("a backtest wrote a plan: got %s, err %v, want ErrNotFound", after, err)
			}
		})
	}
}

func TestAStoredWeekThatDoesNotReadStopsTheJob(t *testing.T) {
	for _, kind := range []string{"plan", "log"} {
		t.Run(kind, func(t *testing.T) {
			db, llm := plannerDB(t), &submitter{}
			putWeekDoc(t, db, testWeek, kind, "generated", map[string]any{"days": "x"})
			r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{}, nil)
			if r.err == nil {
				t.Fatal("Run planned over a week it could not read: got err nil, want an error")
			}
			wantCalls(t, llm, 0)
			if len(r.days) != 0 {
				t.Errorf("job days %+v, want none", r.days)
			}
		})
	}
}

func TestAJobWithNoDaysAsksTheModelNothing(t *testing.T) {
	db, llm := plannerDB(t), &submitter{}
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{}}, nil)
	if r.err == nil {
		t.Fatal("a job with no days ran: got err nil, want an error")
	}
	wantCalls(t, llm, 0)
}

func TestTheBudgetStopsAJobWhereItsLimitIs(t *testing.T) {
	// c is what the agent weighs for a day's first turn: the request plus the
	// room for the reply. It sends a turn when spent + c is within the cap, so a
	// cap of c-1 sends nothing and a cap of c sends exactly the first turn.
	costDB := plannerDB(t, "pull", "pull")
	withHistory(t, costDB)
	c := turnCost(t, costDB)
	both := []int{1, 2}
	for _, tc := range []struct {
		name              string
		daily, cap, spent int
		days              []int
		replies           []reply
		want              string // "" for a job that ends well, "budget" or "cap" for the limit that stopped it
		calls             int
		reasons           map[int]string // a day's refusal; "" for accepted
		wantSpent         int
	}{
		{name: "no spend today, daily budget left at its default", days: []int{1}, calls: 1, reasons: map[int]string{1: ""}, wantSpent: 100},
		{name: "the whole default budget spent", spent: DailyBudget, days: both, want: "budget"},
		{name: "exactly the daily budget spent", daily: 1000, spent: 1000, days: both, want: "budget"},
		{name: "past the daily budget", daily: 1000, spent: 1500, days: both, want: "budget"},
		// One token left becomes the job's cap, and no turn fits in it.
		{name: "one token left, no job cap", daily: 1000, spent: 999, days: both, want: "budget", reasons: map[int]string{1: "token_cap"}},
		{name: "job cap below what is left", daily: 10 * c, cap: c - 1, days: both, want: "cap", reasons: map[int]string{1: "token_cap"}},
		{name: "what is left below the job cap", daily: 10 * c, spent: 10*c - (c - 1), cap: 5 * c, days: both, want: "budget", reasons: map[int]string{1: "token_cap"}},
		// Equal counts as the job's own cap: the job is not the person's daily limit.
		{name: "what is left equals the job cap", daily: 10 * c, spent: 10*c - (c - 1), cap: c - 1, days: both, want: "cap", reasons: map[int]string{1: "token_cap"}},
		{name: "a job cap of exactly one turn", daily: 10 * c, cap: c, days: []int{1}, calls: 1, reasons: map[int]string{1: ""}, wantSpent: 100},
		// Day 1 reports all it was allowed, so nothing is left for day 2's first turn.
		{name: "job cap used up by day 1", cap: 2 * c, days: both, replies: []reply{{tokens: 2 * c}}, want: "cap", calls: 1,
			reasons: map[int]string{1: "", 2: "token_cap"}, wantSpent: 2 * c},
		{name: "daily budget used up by day 1", daily: 2 * c, days: both, replies: []reply{{tokens: 2 * c}}, want: "budget", calls: 1,
			reasons: map[int]string{1: "", 2: "token_cap"}, wantSpent: 2 * c},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: tc.replies}
			withHistory(t, db)
			if tc.spent > 0 {
				spendToday(t, db, tc.spent)
			}
			p := newPlanner(db, llm)
			p.Daily, p.Cap = tc.daily, tc.cap
			now := time.Now()
			r := runJob(t, context.Background(), p, store.Job{Days: tc.days}, nil)

			var budget errDailyBudget
			isBudget, isCap := errors.As(r.err, &budget), errors.Is(r.err, agent.ErrCap)
			switch {
			case tc.want == "" && r.err != nil:
				t.Fatalf("the job failed: got err %v, want nil", r.err)
			case tc.want == "budget" && !(isBudget && !isCap):
				t.Fatalf("Run returned %v, want the daily budget", r.err)
			case tc.want == "cap" && !(isCap && !isBudget):
				t.Fatalf("Run returned %v, want the job's cap", r.err)
			}
			if isBudget && (!budget.resets.After(now) || budget.resets.Sub(now) > 24*time.Hour) {
				t.Errorf("the budget resets at %v, want within the next day after %v", budget.resets, now)
			}
			wantCalls(t, llm, tc.calls)
			if r.spent != tc.wantSpent {
				t.Errorf("Run reports %d spent, want %d", r.spent, tc.wantSpent)
			}
			if len(r.days) != len(tc.reasons) {
				t.Errorf("job days %+v, want days %v", r.days, tc.reasons)
			}
			for day, code := range tc.reasons {
				if code == "" {
					if !r.days[day].Accepted {
						t.Errorf("day %d: %+v, want it accepted", day, r.days[day])
					}
					continue
				}
				wantReason(t, r, day, code)
			}
		})
	}
}

func TestADayThatKeepsFailingTheChecksIsLostAndTheNextIsPlanned(t *testing.T) {
	off := reply{args: pulldownAt(22, "")}
	db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{off, off}}
	withHistory(t, db)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	wantCalls(t, llm, 3)
	wantReason(t, r, 1, "checks")
	wantStopped(t, r, 1)
	if r.days[1].Tokens != 200 {
		t.Errorf("day 1 spent %d, want its two refused turns", r.days[1].Tokens)
	}
	if !r.days[2].Accepted {
		t.Errorf("day 2: got %+v, want it accepted", r.days[2])
	}
	plan := storedPlan(t, db, testWeek)
	if _, ok := plan[1]; ok || len(plan) != 1 {
		t.Errorf("the week's plan holds days %v, want only day 2", plan)
	}
	if got := dayText(llm, 2); !strings.Contains(got, "No other day of this week is decided yet.") {
		t.Errorf("day 2 says:\n%s\nwant %q", got, "No other day of this week is decided yet.")
	}
}

func TestAModelErrorLosesTheDayAndNotTheJob(t *testing.T) {
	db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{{err: &groq.APIError{Status: 500, Body: "x"}}}}
	withHistory(t, db)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	wantCalls(t, llm, 2)
	wantReason(t, r, 1, "model_error")
	wantStopped(t, r, 1)
	if !r.days[2].Accepted {
		t.Errorf("day 2: got %+v, want it accepted", r.days[2])
	}
}

func TestTheModelsLimitStopsTheJobAndSaysWhenItLifts(t *testing.T) {
	limit := &groq.LimitError{Wait: time.Hour, Err: errors.New("429")}
	db, llm := plannerDB(t, "pull", "pull", "pull"), &submitter{replies: []reply{{tokens: 70}, {err: limit}}}
	withHistory(t, db)
	now := time.Now()
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2, 3}}, nil)
	var got *groq.LimitError
	if !errors.As(r.err, &got) {
		t.Fatalf("Run returned %v, want the model's limit", r.err)
	}
	wantCalls(t, llm, 2)
	if len(r.days) != 2 {
		t.Errorf("job days %+v, want days 1 and 2 only", r.days)
	}
	wantReason(t, r, 2, "model_limit")
	if at := r.days[2].Reason.RetryAt; at == nil || at.Before(now.Add(59*time.Minute)) {
		t.Errorf("the limit lifts at %v, want an hour from %v", at, now)
	}
	wantStopped(t, r, 2)
	if r.spent != 70 {
		t.Errorf("Run reports %d spent, want what day 1 used", r.spent)
	}
}

func TestAnAcceptedDayTellsItsStepsAndAStoppedOneSaysWhy(t *testing.T) {
	off := reply{args: pulldownAt(22, "")}
	db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{{}, off, off}}
	withHistory(t, db)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	if got, want := r.steps[1], []string{"Planning Day 1 · Pull", "Day 1 accepted: 1 exercise"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("day 1 steps %q, want %q", got, want)
	}
	wantStopped(t, r, 2)
	if got := r.steps[2]; len(got) < 3 || got[0] != "Planning Day 2 · Pull" {
		t.Errorf("day 2 steps %q, want the start, what was refused, and why it stopped", got)
	}
}

func TestADayLoggedWhileTheJobWaitedIsSkippedNotPlanned(t *testing.T) {
	db := plannerDB(t, "pull", "pull")
	withHistory(t, db)
	logDay2 := func() { putSets(t, db, testWeek, 2, 25) }
	llm := &submitter{replies: []reply{{before: logDay2}}}
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	wantCalls(t, llm, 1)
	x := r.days[2]
	if x.Accepted || x.Error != "day has logged sets" || x.Reason == nil || x.Reason.Code != store.SkippedForLogs || x.Tokens != 0 {
		t.Errorf("day 2: got %+v, want it skipped for logs with no tokens", x)
	}
	if got := r.steps[2]; len(got) != 1 || got[0] != "Skipped: Day 2 has logged sets" {
		t.Errorf("day 2 steps %q, want [%q]", got, "Skipped: Day 2 has logged sets")
	}
	if plan := storedPlan(t, db, testWeek); len(plan) != 1 || len(plan[1].Exercises) == 0 {
		t.Errorf("the week's plan holds days %v, want only day 1", plan)
	}
}

func TestARestLeftOutIsFilledAndOneGivenIsKept(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra string
		want  int
	}{
		{"left out", "", 90},
		{"given", `,"restSeconds":45`, 45},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := plannerDB(t)
			withHistory(t, db)
			// The latest earlier plan that prescribed the movement says how long to rest.
			putPlan(t, db, 1, "generated", pulldownDay(1, 20, 90))
			llm := &submitter{replies: []reply{{args: pulldownAt(20, tc.extra)}}}
			r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{}, nil)
			if r.err != nil || !r.days[1].Accepted {
				t.Fatalf("day 1: got err %v, %+v, want err nil and it accepted", r.err, r.days[1])
			}
			var doc model.PlanDay
			if err := json.Unmarshal(r.days[1].Doc, &doc); err != nil {
				t.Fatal(err)
			}
			if got := doc.Exercises[0].RestSeconds; got != tc.want {
				t.Errorf("the job day rests %d, want %d", got, tc.want)
			}
			if got := storedPlan(t, db, testWeek)[1].Exercises[0].RestSeconds; got != tc.want {
				t.Errorf("the stored plan rests %d, want %d", got, tc.want)
			}
		})
	}
}

func TestStoppingTheJobStillRecordsTheDayItStoppedOn(t *testing.T) {
	// A backtest reads no logs between days, so the check after each day is all
	// that keeps it from going on.
	for _, backtest := range []bool{false, true} {
		t.Run(fmt.Sprint("backtest ", backtest), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{{before: cancel, err: context.Canceled}}}
			withHistory(t, db)
			r := runJob(t, ctx, newPlanner(db, llm), store.Job{Days: []int{1, 2}, Backtest: backtest}, nil)
			if !errors.Is(r.err, context.Canceled) {
				t.Fatalf("Run returned %v, want the cancel", r.err)
			}
			wantCalls(t, llm, 1)
			wantReason(t, r, 1, "stopped")
			wantStopped(t, r, 1)
			if _, ok := r.days[2]; ok {
				t.Error("day 2 was attempted after the cancel: got a job day, want none")
			}
		})
	}
}

func TestADayAnsweredAfterTheCancelIsNotStored(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{{before: cancel}}}
	withHistory(t, db)
	r := runJob(t, ctx, newPlanner(db, llm), store.Job{Days: []int{1, 2}}, nil)
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("Run returned %v, want the cancel", r.err)
	}
	wantCalls(t, llm, 1)
	wantReason(t, r, 1, "not_stored")
	wantStopped(t, r, 1)
	if r.spent != 100 {
		t.Errorf("Run reports %d spent, want day 1's 100", r.spent)
	}
	if plan := storedPlan(t, db, testWeek); plan != nil {
		t.Errorf("the week's plan holds days %v, want none", plan)
	}
	if _, ok := r.days[2]; ok {
		t.Error("day 2 was attempted after the cancel: got a job day, want none")
	}
}

func TestABacktestDayAnsweredAfterTheCancelIsKeptAndEndsTheJob(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, llm := plannerDB(t, "pull", "pull"), &submitter{replies: []reply{{before: cancel}}}
	withHistory(t, db)
	r := runJob(t, ctx, newPlanner(db, llm), store.Job{Days: []int{1, 2}, Backtest: true}, nil)
	if !errors.Is(r.err, context.Canceled) {
		t.Fatalf("Run returned %v, want the cancel", r.err)
	}
	wantCalls(t, llm, 1)
	if x := r.days[1]; !x.Accepted || len(x.Doc) == 0 {
		t.Errorf("day 1: got %+v, want it accepted with a Doc", x)
	}
	if _, ok := r.days[2]; ok {
		t.Error("day 2 was attempted after the cancel: got a job day, want none")
	}
}

func TestTheCountIsEveryTurnOfEveryDayPlanned(t *testing.T) {
	off := reply{args: pulldownAt(22, ""), tokens: 111}
	// Day 1 is refused once and then passes; day 3 is trained and day 4 is done.
	replies := []reply{off, {tokens: 222}, {tokens: 333}, {tokens: 444}, {tokens: 555}}
	db, llm := plannerDB(t, "pull", "pull", "pull", "pull"), &submitter{replies: replies}
	withHistory(t, db)
	putSets(t, db, testWeek, 3, 25)
	r := runJob(t, context.Background(), newPlanner(db, llm), store.Job{Days: []int{1, 2, 3, 4}}, map[int]bool{4: true})
	if r.err != nil {
		t.Fatal(r.err)
	}
	want := 0
	for _, x := range replies[:len(llm.sent)] {
		want += x.tokens
	}
	if r.spent != want {
		t.Errorf("Run reports %d, want the %d the model reported over %d turns", r.spent, want, len(llm.sent))
	}
	if r.days[1].Tokens != 333 || r.days[3].Tokens != 0 {
		t.Errorf("day 1 spent %d, day 3 (trained) %d, want 333 and 0", r.days[1].Tokens, r.days[3].Tokens)
	}
	if _, ok := r.days[4]; ok {
		t.Error("day 4 was done and still has a job day: got a job day, want none")
	}
}
