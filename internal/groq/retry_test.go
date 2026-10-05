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

func TestRetryingWaitsOutA429(t *testing.T) {
	retryWait = time.Millisecond
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(okReply))
	}))
	defer srv.Close()
	r := Retrying{C: &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}}
	if _, _, err := r.Complete(context.Background(), Chat{}); err != nil || calls.Load() != 2 {
		t.Fatalf("err %v after %d calls, want success on the second", err, calls.Load())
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

func TestRetryingReturnsA413(t *testing.T) {
	retryWait = time.Millisecond
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	r := Retrying{C: &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}}
	if _, _, err := r.Complete(context.Background(), Chat{}); err == nil || calls.Load() != 1 {
		t.Fatalf("err %v after %d calls, want one call and the error", err, calls.Load())
	}
}

// A 503 "over capacity" is retried, not returned.
func TestRetryingBacksOffA503(t *testing.T) {
	retryWait = time.Millisecond
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(okReply))
	}))
	defer srv.Close()
	r := Retrying{C: &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}}
	if _, _, err := r.Complete(context.Background(), Chat{}); err != nil || calls.Load() != 3 {
		t.Fatalf("err %v after %d calls, want success on the third", err, calls.Load())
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
