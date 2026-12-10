package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"
)

const defaultShutdownTimeout = 20 * time.Second

// serveHTTP serves on ln until ctx is cancelled, then stops accepting new connections and
// waits up to timeout for in-flight requests to finish. It returns nil for a clean shutdown.
func serveHTTP(ctx context.Context, srv *http.Server, ln net.Listener, timeout time.Duration) error {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			// A handler ignored the deadline: close the connections rather than hang.
			_ = srv.Close()
			return err
		}
		return nil
	}
}

// shutdownTimeout is how long a process waits for in-flight work on SIGTERM (GW_SHUTDOWN_TIMEOUT).
func shutdownTimeout() time.Duration {
	if raw := os.Getenv("GW_SHUTDOWN_TIMEOUT"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return defaultShutdownTimeout
}
