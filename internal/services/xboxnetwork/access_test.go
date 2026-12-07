package xboxnetwork

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeviceGrantAndProfile(t *testing.T) {
	paths := []string{"/consumers/oauth2/v2.0/devicecode", "/consumers/oauth2/v2.0/token", "/user/authenticate", "/xsts/authorize", "/users/xuid(42)/profile/settings"}
	responses := []string{`{"device_code":"local-fixture","verification_uri":"https://www.microsoft.com/link","user_code":"TEST-ONLY","interval":1,"expires_in":10}`, `{"access_token":"synthetic-ms"}`, `{"Token":"synthetic-user"}`, `{"Token":"synthetic-xsts","DisplayClaims":{"xui":[{"uhs":"100","xid":"42"}]}}`, `{"profileUsers":[{"id":"42"}]}`}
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
	err := checkProfileAccess(context.Background(), client, "00000000-0000-4000-8000-000000000001", func(uri, code string) error {
		if uri != "https://www.microsoft.com/link" || code != "TEST-ONLY" {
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

func TestVerificationURIAllowlist(t *testing.T) {
	for _, uri := range []string{"https://www.microsoft.com/link", "https://microsoft.com/link", "https://www.microsoft.com/devicelogin", "https://microsoft.com/devicelogin"} {
		if !validVerificationURI(uri) {
			t.Error("rejected supported URI")
		}
	}
	for _, uri := range []string{"", "http://www.microsoft.com/link", "https://www.microsoft.com.evil.example/link", "https://account@www.microsoft.com/link", "https://www.microsoft.com:443/link", "https://www.microsoft.com/link?code=PRIVATE", "https://www.microsoft.com/link#private", "https://www.microsoft.com/%6cink", "https://www.microsoft.com/redirect", "https://www.microsoft.com/link\n"} {
		t.Run("reject", func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"device_code": "PRIVATE", "user_code": "PRIVATE", "expires_in": 900, "verification_uri": uri})
			c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})}
			r := newReport()
			err := runAccess(context.Background(), c, "11111111-1111-4111-8111-111111111111", func(string, string) error { t.Fatal("displayed invalid challenge"); return nil }, r)
			data, _ := json.Marshal(r)
			if err == nil || strings.Contains(string(data)+err.Error(), "PRIVATE") {
				t.Fatal("unsafe or accepted challenge")
			}
		})
	}
}
