// Command server is the API the app plugs into. See internal/api.
//
//	go run ./cmd/server                    # 127.0.0.1:8080, no token
//	API_TOKEN=... go run ./cmd/server -addr :8080
//
// Configuration is the environment or .env: DATABASE_URL, GROQ_API_KEY, and
// API_TOKEN. Without a token the server refuses to listen anywhere but
// loopback: an open /v1 on a public address would let anyone spend the Groq
// budget and read the user's profile and notes.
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
	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
)

func main() {
	var (
		addr   = flag.String("addr", "127.0.0.1:8080", "listen address")
		rules  = flag.String("rules", "RULES_OF_CREATION.md", "the rules document, the agent's system prompt")
		effort = flag.String("effort", "low", "reasoning_effort")
		maxOut = flag.Int("max-out", 2500, "max_completion_tokens per turn")
		jobCap = flag.Int("job-cap", 60000, "most one generation job may spend, in tokens")
		daily  = flag.Int("daily", api.DailyBudget, "most one person's jobs may spend in a UTC day, in tokens")
	)
	flag.Parse()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log, *addr, *rules, *effort, *maxOut, *jobCap, *daily); err != nil {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, addr, rulesPath, effort string, maxOut, jobCap, daily int) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	key, err := config.APIKey()
	if err != nil {
		return err
	}
	token := os.Getenv("API_TOKEN")
	if token == "" {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("API_TOKEN is not set: refusing to listen on %s; set a token or use 127.0.0.1", addr)
		}
		log.Warn("API_TOKEN not set; loopback only")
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

	// What would make a day too big to send is found now, not when he asks
	// for a plan. Not fatal: the library, the weeks and the logs still serve.
	if r, err := budget.Check(ctx, dayctx.Source{Rules: rules, DB: db}, api.PersonID, 0, budget.Reserve); err != nil {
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
			r, err := budget.Check(ctx, dayctx.Source{Rules: rules, DB: db, Profile: raw}, api.PersonID, 0, budget.Reserve)
			if err != nil {
				return err
			}
			if p := r.Problem(); p != "" {
				return fmt.Errorf("too big to plan with: %s", p)
			}
			return nil
		},
		Token:       token,
		DailyBudget: daily,
		Log:         log,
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
