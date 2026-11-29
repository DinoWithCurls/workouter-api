// Command server is the API the app plugs into. See internal/api.
//
//	go run ./cmd/server                    # 127.0.0.1:8080
//	go run ./cmd/server -addr :8080        # needs a token: go run ./cmd/token -new <name>
//
// Configuration is the environment or .env: DATABASE_URL and GROQ_API_KEY, and
// WORKOUTER_APP_KEY when a phone enrols itself. Tokens are in the database, one
// per device (cmd/token). Without a live token or an app key the server refuses
// to listen anywhere but loopback, and behind a proxy at all: an open /v1 on a
// public address would let anyone spend the Groq budget and read the person's
// profile and notes. On loopback, /v1 is open until the first token is minted
// and needs one from then on. With an app key it is never open: the first
// device to send the key and its ID enrols, and a revoke frees the place.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"workouter-api/internal/api"
	"workouter-api/internal/budget"
	"workouter-api/internal/config"
	"workouter-api/internal/daycontext"
	"workouter-api/internal/groq"
	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

func main() {
	var (
		addr   = flag.String("addr", "127.0.0.1:8080", "listen address")
		rules  = flag.String("rules", "RULES.md", "the rules document, the agent's system prompt")
		effort = flag.String("effort", "low", "reasoning_effort")
		maxOut = flag.Int("max-out", 2500, "max_completion_tokens per turn")
		jobCap = flag.Int("job-cap", 60000, "most one generation job may spend, in tokens")
		daily  = flag.Int("daily", api.DailyBudget, "most one person's jobs may spend in a UTC day, in tokens")
		trust  = flag.Bool("trust-forwarded", false, "take the client address from the last X-Forwarded-For hop: for a proxy on this machine")
	)
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log, *addr, *rules, *effort, *maxOut, *jobCap, *daily, *trust); err != nil {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, addr, rulesPath, effort string, maxOut, jobCap, daily int, trustForwarded bool) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	appKey := config.AppKey()
	key, err := config.APIKey()
	if err != nil {
		return err
	}
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()
	db := store.New(pool)
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database %s: %w (is it up? `docker compose up -d`)", config.RedactURL(url), err)
	}

	counts, err := db.TokenCounts(ctx)
	if err != nil {
		return err
	}
	warn, err := listenCheck(addr, trustForwarded, appKey != "", counts)
	if err != nil {
		return err
	}
	if warn != "" {
		log.Warn(warn)
	}

	// What would make a day too big to send is found now, not when a plan is
	// asked for. Not fatal: the library, the weeks and the logs still serve.
	if r, err := budget.Check(ctx, daycontext.Source{Rules: rules, DB: db}, api.PersonID, 0, budget.Reserve); err != nil {
		log.Warn("budget not checked", "err", err)
	} else if p := r.Problem(); p != "" {
		log.Error("budget: a day will not fit the gate", "problem", p)
	}

	// The connection that holds the model lock is held for the process's
	// life; closing it releases the lock.
	owner, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer owner.Release()

	llmLog := func(s string) { log.Info("agent", "line", s) }
	s := &api.Server{
		Store: db,
		Planner: &api.AgentPlanner{
			DB: db, Rules: rules, Effort: effort, MaxOut: maxOut, Cap: jobCap, Daily: daily, Log: llmLog,
			LLM: groq.Retrying{C: groq.New(key), Log: llmLog},
		},
		Ingest:    func(ctx context.Context) (ingest.Counts, error) { return ingest.Rebuild(ctx, db, 0, false) },
		Movements: api.StoreMovements{DB: db, Rules: rules},
		Claim:     func(ctx context.Context) (bool, error) { return store.ClaimModel(ctx, owner, key) },
		CheckProfile: func(ctx context.Context, raw []byte) error {
			r, err := budget.Check(ctx, daycontext.Source{Rules: rules, DB: db, Profile: raw}, api.PersonID, 0, budget.Reserve)
			if err != nil {
				return err
			}
			if p := r.Problem(); p != "" {
				return fmt.Errorf("too big to plan with: %s", p)
			}
			return nil
		},
		CheckPlan: func(ctx context.Context, week int, p workout.Plan) ([]validate.Finding, error) {
			c, err := daycontext.Source{Rules: rules, DB: db}.Load(ctx, api.PersonID, week)
			if err != nil {
				return nil, err
			}
			return validate.Plan(p, week, c.Facts()), nil
		},
		DailyBudget:    daily,
		TrustForwarded: trustForwarded,
		AppKey:         appKey,
		Log:            log,
	}
	if err := s.Start(ctx); err != nil {
		return err
	}
	srv := &http.Server{
		Addr: addr, Handler: s.Handler(),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	log.Info("listening", "addr", addr, "database", config.RedactURL(url))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// listenCheck refuses to start where /v1 would be open to anyone without a token, and
// returns the warning, if any, that the state deserves. With an app key /v1 is
// closed whatever the tokens, so nothing is refused.
func listenCheck(addr string, trustForwarded, haveAppKey bool, counts store.TokenCounts) (warn string, err error) {
	switch {
	case counts.Active > 0:
		return "", nil
	case haveAppKey:
		return "no device enrolled; the first request with the app key enrols it", nil
	case trustForwarded:
		return "", errors.New("no live API token and no app key behind a proxy: set WORKOUTER_APP_KEY, or mint a token with `go run ./cmd/token -new <name>`")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", fmt.Errorf("no live API token: refusing to listen on %s; mint one with `go run ./cmd/token -new <name>` or use 127.0.0.1", addr)
	}
	if counts.Ever == 0 {
		return "no API token minted; /v1 is open, loopback only", nil
	}
	return "every API token is revoked; /v1 refuses all requests until one is minted", nil
}
