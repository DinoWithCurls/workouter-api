package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a Server's time, moved by the test.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// get is a GET /v1/library with this token (none when empty) and extra headers.
func get(t *testing.T, srv *httptest.Server, token string, hdr ...string) (int, http.Header, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+"/v1/library", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, res.Header, out
}

func withClock(c *clock) func(*Server) { return func(s *Server) { s.Now = c.Now } }

func TestV1IsOpenOnlyBeforeAnyTokenExists(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	for _, tok := range []string{"", "anything"} {
		if c, _, _ := get(t, srv, tok); c != 200 {
			t.Errorf("no tokens minted, token %q: %d, want 200", tok, c)
		}
	}

	m.mint("tok-phone", "phone")
	for _, tok := range []string{"", "tok-phon", "tok-phone2"} {
		if c, _, _ := get(t, srv, tok); c != 401 {
			t.Errorf("tokens exist, token %q: %d, want 401", tok, c)
		}
	}
	if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
		t.Errorf("the right token: %d, want 200", c)
	}
	if c, _, _ := call(t, srv, "GET", "/healthz", "", ""); c != 200 {
		t.Errorf("healthz needs no token: status %d, want 200", c)
	}
	// The Authorization header must be a Bearer one.
	req, _ := http.NewRequest("GET", srv.URL+"/v1/library", nil)
	req.Header.Set("Authorization", "tok-phone")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Errorf("a token without Bearer: got %v, err %v, want status 401", res, err)
	}
}

func TestARevokedTokenFailsOnTheNextRequestAndNeverReopensV1(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.mint("tok-phone", "phone")
	m.mint("tok-tablet", "tablet")
	for _, tok := range []string{"tok-phone", "tok-tablet"} {
		if c, _, _ := get(t, srv, tok); c != 200 {
			t.Fatalf("%s before revoke: status %d, want 200", tok, c)
		}
	}
	m.revoke("tok-phone")
	if c, _, _ := get(t, srv, "tok-phone"); c != 401 {
		t.Errorf("revoked token: %d, want 401", c)
	}
	if c, _, _ := get(t, srv, "tok-tablet"); c != 200 {
		t.Errorf("revoking one token stopped another: status %d, want 200", c)
	}
	m.revoke("tok-tablet")
	for _, tok := range []string{"", "tok-tablet"} {
		if c, _, _ := get(t, srv, tok); c != 401 {
			t.Errorf("all revoked, token %q: %d, want 401: a revoked box must not open up", tok, c)
		}
	}
}

func TestATokenIsHeldToItsRequestRate(t *testing.T) {
	clk := newClock()
	m, _, srv, _ := setupWith(t, "tok-phone", withClock(clk))
	m.mint("tok-tablet", "tablet")
	for i := 0; i < RequestBurst; i++ {
		if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
			t.Fatalf("request %d of the burst: status %d, want 200", i+1, c)
		}
	}
	c, h, body := get(t, srv, "tok-phone")
	if c != 429 || body["code"] != "rate_limited" || body["error"] == "" {
		t.Fatalf("past the burst: status %d, body %v, want 429, code rate_limited and an error", c, body)
	}
	if h.Get("Retry-After") != "1" {
		t.Errorf("Retry-After %q, want 1: one request refills in 0.2s", h.Get("Retry-After"))
	}
	if c, _, _ := get(t, srv, "tok-tablet"); c != 200 {
		t.Errorf("another device is held by this one's limit: status %d, want 200", c)
	}
	clk.advance(time.Second)
	for i := 0; i < RequestsPerSecond; i++ {
		if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
			t.Errorf("after a second, request %d: %d, want 200", i+1, c)
		}
	}
	if c, _, _ := get(t, srv, "tok-phone"); c != 429 {
		t.Errorf("a second refills %d, not more: status %d, want 429", RequestsPerSecond, c)
	}
}

func TestNewJobsHaveTheirOwnHourlyLimit(t *testing.T) {
	clk := newClock()
	_, _, srv, _ := setupWith(t, "tok-phone", withClock(clk))
	post := func() (int, http.Header) {
		c, _, h := call(t, srv, "POST", "/v1/jobs", "tok-phone", `{"kind":"plan","week":7,"days":[1]}`)
		return c, h
	}
	for i := 0; i < JobsBurst; i++ {
		if c, _ := post(); c == 429 {
			t.Fatalf("job request %d of the burst was limited: status 429, want any other", i+1)
		}
	}
	c, h := post()
	if c != 429 || h.Get("Retry-After") != "600" {
		t.Fatalf("past the job burst: %d, Retry-After %q; want 429 and 600: a job every 3600/%d s", c, h.Get("Retry-After"), JobsPerHour)
	}
	// The general limit is a different bucket: reading is still fine, and
	// does not give a job back.
	if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
		t.Errorf("a read while jobs are limited: status %d, want 200", c)
	}
	if c, _ := post(); c != 429 {
		t.Errorf("a read refilled the jobs bucket: status %d, want 429", c)
	}
	clk.advance(time.Hour / JobsPerHour)
	if c, _ := post(); c == 429 {
		t.Error("a job request after the refill interval was still limited: got status 429, want any other")
	}
}

func TestOpenLocalV1IsNotHeldToTheDeviceLimits(t *testing.T) {
	_, _, srv, _ := setupWith(t, "", withClock(newClock()))
	for i := 0; i < 2*RequestBurst; i++ {
		if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`); c == 429 {
			t.Fatalf("request %d with no token was limited: status 429, want any other", i+1)
		}
	}
}

func TestAnAddressThatKeepsFailingIsSlowedButItsRightTokenIsNot(t *testing.T) {
	clk := newClock()
	_, _, srv, _ := setupWith(t, "tok-phone", withClock(clk))
	for i := 0; i < BadAuthBurst; i++ {
		if c, _, _ := get(t, srv, fmt.Sprintf("guess-%d", i)); c != 401 {
			t.Fatalf("wrong token %d: %d, want 401", i, c)
		}
	}
	c, h, body := get(t, srv, "guess-again")
	if c != 429 || body["code"] != "rate_limited" {
		t.Fatalf("a wrong token after %d failures: %d %v, want 429", BadAuthBurst, c, body)
	}
	if h.Get("Retry-After") != "6" {
		t.Errorf("Retry-After %q, want 6: one failure forgiven every 6s", h.Get("Retry-After"))
	}
	if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
		t.Errorf("the right token from the same address: %d, want 200: guesses must not lock it out", c)
	}
	clk.advance(2500 * time.Millisecond)
	if _, h, _ := get(t, srv, "guess-again"); h.Get("Retry-After") != "4" {
		t.Errorf("Retry-After %q 2.5s later, want 4: 3.5s rounds up", h.Get("Retry-After"))
	}
	clk.advance(3500 * time.Millisecond)
	if c, _, _ := get(t, srv, "guess-later"); c != 401 {
		t.Errorf("a wrong token after the wait: %d, want 401", c)
	}
}

func TestGoodRequestsAreNotFailures(t *testing.T) {
	clk := newClock()
	_, _, srv, _ := setupWith(t, "tok-phone", withClock(clk))
	for i := 0; i < 5*BadAuthBurst; i++ {
		clk.advance(time.Second)
		if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
			t.Fatalf("good request %d: status %d, want 200", i, c)
		}
	}
}

func TestForwardedForCountsOnlyWhenTrusted(t *testing.T) {
	fail := func(srv *httptest.Server, xff string) int {
		c, _, _ := get(t, srv, "wrong", "X-Forwarded-For", xff)
		return c
	}
	t.Run("trusted: the last hop is the caller", func(t *testing.T) {
		_, _, srv, _ := setupWith(t, "tok-phone", func(s *Server) { s.Now = newClock().Now; s.TrustForwarded = true })
		for i := 0; i < BadAuthBurst; i++ {
			// The first hop is whatever the caller wrote; it changes every time.
			if c := fail(srv, fmt.Sprintf("9.9.9.%d, 2.2.2.2", i)); c != 401 {
				t.Fatalf("failure %d: status %d, want 401", i, c)
			}
		}
		if c := fail(srv, "1.1.1.1, 2.2.2.2"); c != 429 {
			t.Errorf("the same last hop after %d failures: %d, want 429", BadAuthBurst, c)
		}
		if c := fail(srv, "2.2.2.2, 3.3.3.3"); c != 401 {
			t.Errorf("another last hop: %d, want 401: it has not failed before", c)
		}
	})
	t.Run("not trusted: the header is ignored", func(t *testing.T) {
		_, _, srv, _ := setupWith(t, "tok-phone", func(s *Server) { s.Now = newClock().Now })
		for i := 0; i < BadAuthBurst; i++ {
			fail(srv, fmt.Sprintf("8.8.8.%d", i))
		}
		if c := fail(srv, "7.7.7.7"); c != 429 {
			t.Errorf("a new forwarded address after %d failures: %d, want 429: every caller is the connection's", BadAuthBurst, c)
		}
	})
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		name  string
		trust bool
		xff   []string
		want  string
	}{
		{"untrusted, no header", false, nil, "10.0.0.5"},
		{"untrusted, header ignored", false, []string{"1.2.3.4"}, "10.0.0.5"},
		{"trusted, no header", true, nil, "10.0.0.5"},
		{"trusted, one hop", true, []string{"1.2.3.4"}, "1.2.3.4"},
		{"trusted, last of two hops", true, []string{"1.2.3.4, 5.6.7.8"}, "5.6.7.8"},
		{"trusted, last of two headers", true, []string{"1.2.3.4", "5.6.7.8"}, "5.6.7.8"},
		{"trusted, last of three hops", true, []string{"1.1.1.1, 2.2.2.2, 3.3.3.3"}, "3.3.3.3"},
		{"trusted, spaces around an IPv6 hop", true, []string{" 2001:db8::1 "}, "2001:db8::1"},
		{"trusted, last hop not an IP", true, []string{"1.2.3.4, not-an-ip"}, "10.0.0.5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "10.0.0.5:4321"
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := clientIP(r, c.trust); got != c.want {
				t.Errorf("clientIP(trust=%v, xff=%q) = %q, want %q", c.trust, c.xff, got, c.want)
			}
		})
	}
}

func TestIdleLimitersAreForgottenAndTheMapIsBounded(t *testing.T) {
	l := newLimiters(1, 1)
	t0 := time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)
	l.allow("a", t0)
	l.allow("b", t0.Add(8*time.Minute))
	size := func() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.by) }

	l.allow("c", t0.Add(9*time.Minute))
	if size() != 3 {
		t.Errorf("after 9 minutes %d limiters, want 3: none idle for 10 yet", size())
	}
	l.allow("c", t0.Add(11*time.Minute))
	if n := size(); n != 2 {
		t.Errorf("after 11 minutes %d limiters, want 2 (a idled out)", n)
	}

	now := t0.Add(time.Hour)
	for i := 0; i < maxHeld+50; i++ {
		l.allow(fmt.Sprintf("k%d", i), now)
	}
	if n := size(); n > maxHeld {
		t.Errorf("%d limiters held, want at most %d", n, maxHeld)
	}
}

func TestOneLogLinePerRequestWithoutSecrets(t *testing.T) {
	var buf bytes.Buffer
	_, _, srv, _ := setupWith(t, "tok-secret-value", func(s *Server) {
		s.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	})
	get(t, srv, "tok-secret-value")
	call(t, srv, "GET", "/v1/weeks/7", "tok-secret-value", "")
	get(t, srv, "wrong-token-value")
	call(t, srv, "PUT", "/v1/profile", "tok-secret-value", `{"private":"profile-body"}`)
	call(t, srv, "GET", "/healthz", "", "")

	type line struct {
		Msg, Method, Route, Token, IP string
		Status                        int
		Ms                            *int64
	}
	var got []line
	for _, raw := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var l line
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if l.Msg == "request" {
			got = append(got, l)
		}
	}
	want := []line{
		{Method: "GET", Route: "/v1/library", Token: "phone", Status: 200},
		{Method: "GET", Route: "/v1/weeks/{week}", Token: "phone"},
		{Method: "GET", Route: "/v1/library", Token: "", Status: 401},
		{Method: "PUT", Route: "/v1/profile", Token: "phone"},
		{Method: "GET", Route: "/healthz", Token: "", Status: 200},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d request lines, want %d:\n%s", len(got), len(want), buf.String())
	}
	for i, w := range want {
		g := got[i]
		if g.Method != w.Method || g.Route != w.Route || g.Token != w.Token || g.IP != "127.0.0.1" || g.Ms == nil || (w.Status != 0 && g.Status != w.Status) {
			t.Errorf("line %d: %+v, want %+v from 127.0.0.1 with ms", i, g, w)
		}
	}
	for _, secret := range []string{"tok-secret-value", "wrong-token-value", "Authorization", "Bearer", "profile-body", "/weeks/7"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("the log carries a secret: want no %q in:\n%s", secret, buf.String())
		}
	}
}
