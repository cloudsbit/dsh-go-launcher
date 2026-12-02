package health

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A running DSH server returns 401 on "/" before the user logs in. That is a
// healthy, expected response — WaitReady must treat any HTTP status as ready.
func TestWaitReadyAcceptsAnyHTTPStatus(t *testing.T) {
	for _, status := range []int{
		http.StatusOK,
		http.StatusFound,              // 302 redirect to login
		http.StatusUnauthorized,       // 401 — the bug that caused false timeouts
		http.StatusForbidden,          // 403
		http.StatusServiceUnavailable, // 503 still means the listener is up
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := WaitReady(ctx, srv.URL, 20*time.Millisecond); err != nil {
				t.Fatalf("status %d should count as ready, got: %v", status, err)
			}
		})
	}
}

func TestWaitReadyTimesOutWhenServerNeverResponds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := WaitReady(ctx, "http://127.0.0.1:1/", 20*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error for an unreachable server")
	}
	if !strings.Contains(err.Error(), "DSH not ready") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("took too long to honor context deadline: %v", elapsed)
	}
}
