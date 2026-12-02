package health

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// WaitReady blocks until url responds with any HTTP response, or ctx expires.
//
// The launcher only needs to know that the DSH server is listening and serving
// requests; it must not require a successful (2xx/3xx) status. DSH protects its
// root path and returns 401 when no session is authenticated — that is a healthy,
// expected response and the WebView handles the login. Treating 401/403/etc. as
// failures made the launcher time out even though the service was fully up.
func WaitReady(ctx context.Context, url string, interval time.Duration) error {
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var lastErr error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err == nil {
			resp, e := client.Do(req)
			if e == nil {
				// Drain and close so the connection can be reused.
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				// Any HTTP status means the server is up. DSH returns 401 on "/"
				// before login, which is normal — the WebView deals with auth.
				return nil
			}
			lastErr = e
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			return fmt.Errorf("DSH not ready: %w", lastErr)
		case <-ticker.C:
		}
	}
}

func PortReachable(host string, timeout time.Duration) bool {
	c, err := net.DialTimeout("tcp", host, timeout)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
