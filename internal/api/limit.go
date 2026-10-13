package api

import (
	"context"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// What one device, and one address, may ask of the server. Nothing here bills
// anyone; the limits keep a looping client or a guessed token from burning the
// Groq day or the box.
const (
	// A token's requests to any /v1 route.
	RequestsPerSecond = 5
	RequestBurst      = 20
	// A token's POST /v1/jobs: each one can spend a day's planning.
	JobsPerHour = 6
	JobsBurst   = 3
	// An address's requests that failed auth. Past the burst its wrong
	// tokens get 429, not 401; a right token from it still gets through.
	BadAuthPerMinute = 10
	BadAuthBurst     = 10
)

const (
	// A limiter idle this long is forgotten, and a full map drops one to make room.
	idleAfter  = 10 * time.Minute
	sweepEvery = time.Minute
	maxHeld    = 10000
)

// limiters is one rate limiter per key. A key's limiter is kept only while it
// is in use, so a flood of keys cannot grow the map without bound.
type limiters struct {
	rate  rate.Limit
	burst int

	mu    sync.Mutex
	by    map[string]*held
	swept time.Time
}

type held struct {
	lim  *rate.Limiter
	seen time.Time
}

func newLimiters(r rate.Limit, burst int) *limiters {
	return &limiters{rate: r, burst: burst, by: map[string]*held{}}
}

// forget drops what has been idle, at most once per sweepEvery. mu is held.
func (l *limiters) forget(now time.Time) {
	if now.Sub(l.swept) < sweepEvery {
		return
	}
	l.swept = now
	for k, h := range l.by {
		if now.Sub(h.seen) >= idleAfter {
			delete(l.by, k)
		}
	}
}

// get is the key's limiter, made if it is new. mu is held.
func (l *limiters) get(key string, now time.Time) *held {
	l.forget(now)
	h, ok := l.by[key]
	if !ok {
		if len(l.by) >= maxHeld {
			for k := range l.by {
				delete(l.by, k)
				break
			}
		}
		h = &held{lim: rate.NewLimiter(l.rate, l.burst)}
		l.by[key] = h
	}
	h.seen = now
	return h
}

// allow spends one for key if it has one, and says how long to wait if not.
// Not spending leaves the limiter as it was.
func (l *limiters) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.get(key, now).lim.ReserveN(now, 1)
	d := r.DelayFrom(now)
	if d > 0 {
		r.CancelAt(now)
	}
	return d == 0, d
}

// refuse answers 429 with the whole seconds until the caller may try again.
func refuse(w http.ResponseWriter, wait time.Duration, msg string) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeCode(w, http.StatusTooManyRequests, "rate_limited", msg)
}

// reqInfo is what the layers around a handler learn about a request: the log
// line reads it last. The token is empty until auth finds one.
type reqInfo struct {
	ip        string
	tokenID   string
	tokenName string
}

type infoKey struct{}

func infoOf(r *http.Request) *reqInfo {
	i, _ := r.Context().Value(infoKey{}).(*reqInfo)
	if i == nil {
		i = &reqInfo{}
	}
	return i
}

func withInfo(r *http.Request, i *reqInfo) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), infoKey{}, i))
}

// clientIP is who sent the request. Behind a proxy on this machine every
// caller's connection is loopback, so with trustForwarded it is the last
// address in X-Forwarded-For: the one the proxy appended, which the caller
// could not have written. Without it the header is ignored; anyone can send it.
func clientIP(r *http.Request, trustForwarded bool) string {
	if trustForwarded {
		all := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
		if i := strings.LastIndex(all, ","); i >= 0 {
			all = all[i+1:]
		}
		if ip := net.ParseIP(strings.TrimSpace(all)); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
