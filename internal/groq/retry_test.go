package groq

import (
	"context"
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

// 2026-09-28: "no route to host" ended an eval run instead of being retried.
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

// 2026-09-28: "over capacity" (503) ended an eval run instead of being retried.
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
