package groq

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const okReply = `{"choices":[{"message":{"content":"{}"},"finish_reason":"stop"}],"usage":{}}`

// failsEveryCall is a fails count no test reaches: every call gets the status.
const failsEveryCall = 1 << 30

func TestRetrying(t *testing.T) {
	for _, c := range []struct {
		name      string
		status    int // what the first `fails` calls are answered with
		fails     int
		wantErr   bool
		wantCalls int
	}{
		{"a 429 is waited out", http.StatusTooManyRequests, 1, false, 2},
		{"a 413 is returned", http.StatusRequestEntityTooLarge, failsEveryCall, true, 1},
		// A 503 "over capacity" is retried, not returned.
		{"a 503 is backed off", http.StatusServiceUnavailable, 2, false, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			retryWait = time.Millisecond
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if int(calls.Add(1)) <= c.fails {
					w.WriteHeader(c.status)
					return
				}
				w.Write([]byte(okReply))
			}))
			defer srv.Close()
			r := Retrying{C: &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}}
			_, _, err := r.Complete(context.Background(), Chat{})
			if (err != nil) != c.wantErr || int(calls.Load()) != c.wantCalls {
				t.Fatalf("err %v after %d calls, want error=%v after %d calls", err, calls.Load(), c.wantErr, c.wantCalls)
			}
		})
	}
}

// A dropped connection is retried, not returned.
func TestRetryingRetriesADroppedConnection(t *testing.T) {
	retryWait = time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listening: the first call cannot connect

	var calls atomic.Int32
	up := make(chan struct{})
	go func() {
		// Bring the server up once the first attempt has failed.
		time.Sleep(20 * time.Millisecond)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			close(up)
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Write([]byte(okReply))
		})}
		close(up)
		srv.Serve(l)
	}()
	retryWait = 50 * time.Millisecond
	r := Retrying{C: &Client{Key: "k", BaseURL: "http://" + addr, HTTP: &http.Client{Timeout: time.Second}}}
	_, _, err = r.Complete(context.Background(), Chat{})
	<-up
	if err != nil || calls.Load() != 1 {
		t.Fatalf("err %v, %d calls reached the server; want the retry to succeed", err, calls.Load())
	}
}

// A day's limit asks for hours. That is returned at once, not slept on.
func TestRetryingReturnsALongLimitAtOnce(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("retry-after", "7200")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	r := Retrying{C: &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}}
	start := time.Now()
	_, _, err := r.Complete(context.Background(), Chat{})
	var lim *LimitError
	if !errors.As(err, &lim) || lim.Wait < time.Hour || calls.Load() != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("err %v after %d calls in %s, want a LimitError at once", err, calls.Load(), time.Since(start))
	}
}
