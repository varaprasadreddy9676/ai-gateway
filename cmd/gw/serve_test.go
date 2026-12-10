package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// TestServeHTTPDrainsInFlightRequests proves that cancelling the context shuts the
// server down only after the request that is already running has finished.
func TestServeHTTPDrainsInFlightRequests(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serveHTTP(ctx, srv, listener, 2*time.Second) }()

	response := make(chan int, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			response <- 0
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		response <- resp.StatusCode
	}()
	<-started
	cancel()
	select {
	case err := <-served:
		t.Fatalf("serveHTTP returned before the in-flight request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if status := <-response; status != http.StatusOK {
		t.Fatalf("in-flight request status = %d, want 200", status)
	}
	if err := <-served; err != nil {
		t.Fatalf("graceful shutdown returned %v", err)
	}
}

// TestServeHTTPBoundsShutdown proves a hung handler cannot block shutdown forever.
func TestServeHTTPBoundsShutdown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	block := make(chan struct{})
	defer close(block)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-block
	})}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serveHTTP(ctx, srv, listener, 100*time.Millisecond) }()

	go func() { _, _ = http.Get("http://" + listener.Addr().String()) }()
	<-started
	cancel()
	select {
	case err := <-served:
		if err == nil {
			t.Fatal("serveHTTP reported a clean shutdown while a handler was still hung")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serveHTTP did not return within the shutdown timeout")
	}
}

func TestShutdownTimeoutFromEnv(t *testing.T) {
	t.Setenv("GW_SHUTDOWN_TIMEOUT", "45s")
	if got := shutdownTimeout(); got != 45*time.Second {
		t.Fatalf("shutdownTimeout() = %v, want 45s", got)
	}
	t.Setenv("GW_SHUTDOWN_TIMEOUT", "not-a-duration")
	if got := shutdownTimeout(); got != 20*time.Second {
		t.Fatalf("shutdownTimeout() with invalid value = %v, want the 20s default", got)
	}
}
