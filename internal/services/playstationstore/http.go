package playstationstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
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
		resp, err := c.do(req)
		if err != nil {
			return errors.New("PSN request unavailable")
		}
		if resp.StatusCode == http.StatusOK {
			err := decodePSNResponse(resp.Body, destination, append([]string{access}, sessionSecrets(ctx)...))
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

// Never follow provider redirects, including method-preserving redirects that
// could resend a refresh token in a POST body even without auth headers.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	client := *c.httpClient
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client.Do(req)
}

type psnSecretsKey struct{}

func sessionSecrets(ctx context.Context) []string {
	values, _ := ctx.Value(psnSecretsKey{}).([]string)
	return values
}

// Validate decoded strings because a provider may echo credentials, including
// JSON-escaped values, even in a nominally successful response.
func decodePSNResponse(body io.Reader, destination any, secrets []string) error {
	const maxBytes = 8 << 20
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return errors.New("invalid PSN response")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errors.New("invalid PSN response")
		}
		if value, ok := token.(string); ok {
			for _, secret := range secrets {
				if secret != "" && strings.Contains(value, secret) {
					return errors.New("invalid PSN response")
				}
			}
		}
	}
	if err := json.Unmarshal(data, destination); err != nil {
		return errors.New("invalid PSN response")
	}
	return nil
}
