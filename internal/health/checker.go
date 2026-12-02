package health

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

func WaitReady(ctx context.Context, url string, interval time.Duration) error {
	client := &http.Client{
		Timeout: 4 * time.Second,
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
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 400 {
					return nil
				}
				lastErr = fmt.Errorf("HTTP status %d", resp.StatusCode)
			} else {
				lastErr = e
			}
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
