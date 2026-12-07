package xboxnetwork

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeviceGrantAndProfile(t *testing.T) {
	paths := []string{"/consumers/oauth2/v2.0/devicecode", "/consumers/oauth2/v2.0/token", "/user/authenticate", "/xsts/authorize", "/users/xuid(42)/profile/settings"}
	responses := []string{`{"device_code":"local-fixture","user_code":"TEST-ONLY","interval":1,"expires_in":10}`, `{"access_token":"synthetic-ms"}`, `{"Token":"synthetic-user"}`, `{"Token":"synthetic-xsts","DisplayClaims":{"xui":[{"uhs":"100","xid":"42"}]}}`, `{"profileUsers":[{"id":"42"}]}`}
	index := 0
	client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if index >= len(paths) || req.URL.Scheme != "https" || req.URL.Path != paths[index] {
			t.Fatalf("unexpected request %d", index)
		}
		if index == 4 && req.Header.Get("Authorization") != "XBL3.0 x=100;synthetic-xsts" {
			t.Fatal("incorrect Xbox authorization")
		}
		body := responses[index]
		index++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	err := checkProfileAccess(context.Background(), client, "00000000-0000-4000-8000-000000000001", func(code string) error {
		if code != "TEST-ONLY" {
			t.Fatal("wrong verification code")
		}
		return nil
	})
	if err != nil || index != len(paths) {
		t.Fatalf("incomplete exchange: %v", err)
	}
}

func TestRefusalAndMalformedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"denied", 403, "private-provider-detail"}, {"rate-limited", 429, "private-provider-detail"}, {"malformed", 200, "{"}, {"missing-identity", 200, `{"Token":"private-provider-detail"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				count++
				if count == 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Token":"fixture"}`))}, nil
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			err := verifyXboxProfile(context.Background(), client, "synthetic-ms")
			if err == nil || count != 2 || strings.Contains(err.Error(), "private-provider-detail") {
				t.Fatalf("expected sanitized terminal failure: %v", err)
			}
		})
	}
}
