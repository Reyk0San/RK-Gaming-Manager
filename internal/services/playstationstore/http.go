package playstationstore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

func (c *Client) get(ctx context.Context, endpoint, access string, destination any) error {
	for attempt := 0; ; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return errors.New("invalid PSN request")
		}
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("Apollo-Require-Preflight", "true")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return errors.New("PSN request unavailable")
		}
		if resp.StatusCode == http.StatusOK {
			err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(destination)
			_ = resp.Body.Close()
			if err != nil {
				return errors.New("invalid PSN response")
			}
			return nil
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || attempt >= 2 {
			return responseStatus(resp.StatusCode)
		}
		delay := time.Duration(1<<attempt) * time.Second
		if after := resp.Header.Get("Retry-After"); after != "" {
			if seconds, err := strconv.Atoi(after); err == nil && seconds >= 0 {
				if seconds > 30 {
					return responseStatus(resp.StatusCode)
				}
				delay = time.Duration(seconds) * time.Second
			} else if until, err := http.ParseTime(after); err == nil {
				delay = max(0, time.Until(until))
				if delay > 30*time.Second {
					return responseStatus(resp.StatusCode)
				}
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
