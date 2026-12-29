package xboxnetwork

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
)

func TestSafeTransportErrors(t *testing.T) {
	const private = "PRIVATE-fixture"
	for _, tc := range []struct {
		name     string
		err      error
		category string
	}{
		{"dns", &net.DNSError{Name: private, Err: "no such host"}, "dns_failure"},
		{"refused", &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, "connection_refused"},
		{"timeout", context.DeadlineExceeded, "connection_timeout"},
		{"cancel", context.Canceled, "context_cancelled"},
		{"roots", x509.SystemRootsError{}, "trust_store_unavailable"},
		{"authority", x509.UnknownAuthorityError{}, "tls_unknown_authority"},
		{"expired", x509.CertificateInvalidError{Reason: x509.Expired}, "tls_certificate_invalid"},
		{"handshake", tls.RecordHeaderError{Msg: private}, "tls_handshake_failure"},
		{"proxy", &net.OpError{Op: "proxyconnect", Err: errors.New(private)}, "proxy_failure"},
		{"protocol", &http.ProtocolError{ErrorString: private}, "http_protocol_error"}, //nolint:staticcheck // SA1019: verify legacy protocol error classification
		{"unknown", errors.New(private), "transport_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return nil, &url.Error{Op: "POST", URL: "https://private.invalid/?key=" + private, Err: tc.err}
			})}
			r := newReport()
			err := runAccess(context.Background(), c, "11111111-1111-4111-8111-111111111111", func(string, string) error { t.Fatal("unexpected challenge"); return nil }, r)
			raw, _ := json.Marshal(r)
			if err == nil || !strings.Contains(err.Error(), tc.category) || r["oauth"].Diagnostic != tc.category || r["oauth"].HTTP != 0 || strings.Contains(string(raw)+err.Error(), private) {
				t.Fatalf("incorrect classification for %s", tc.name)
			}
		})
	}
}

func TestDeviceHTTPFailuresKeepOnlySafeFields(t *testing.T) {
	for _, tc := range []struct {
		code                     int
		body, diagnostic, status string
	}{
		{400, `{"error":"invalid_scope","error_description":"SECRET"}`, "invalid_scope", "ERROR"},
		{400, `{"error":"SECRET"}`, "request failed or response invalid", "ERROR"},
		{401, "SECRET", "request failed or response invalid", "DENIED"},
		{403, "SECRET", "request failed or response invalid", "DENIED"},
		{429, "SECRET", "request failed or response invalid", "RATE LIMITED"},
		{200, "SECRET", "invalid_json_response", "ERROR"},
	} {
		c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		r := newReport()
		err := runAccess(context.Background(), c, "11111111-1111-4111-8111-111111111111", func(string, string) error { t.Fatal("unexpected challenge"); return nil }, r)
		raw, _ := json.Marshal(r)
		if err == nil || r["oauth"].Diagnostic != tc.diagnostic || r["oauth"].HTTP != tc.code || r["oauth"].Status != tc.status || strings.Contains(string(raw)+err.Error(), "SECRET") {
			t.Errorf("unexpected report for HTTP %d", tc.code)
		}
	}
}

func TestRealTLSAndRedirectFailures(t *testing.T) {
	c := secureClient()
	defer c.CloseIdleConnections()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("untrusted request reached handler") }))
	defer upstream.Close()
	code, err := request(context.Background(), c, "GET", upstream.URL, "", nil, nil, nil)
	if code != 0 || err != diagnostic("tls_unknown_authority") {
		t.Fatalf("unexpected CA result: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Error("followed redirect")
		}
		w.Header().Set("Location", "/destination?private=SECRET")
		w.WriteHeader(307)
	}))
	defer server.Close()
	code, err = request(context.Background(), c, "GET", server.URL, "", nil, nil, nil)
	if code != 307 || fmt.Sprint(err) != "redirect_refused" {
		t.Fatal("incorrect redirect classification")
	}
}

func TestProxyConnectFailure(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "SECRET", http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	u, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := secureClient()
	defer c.CloseIdleConnections()
	c.Transport.(*http.Transport).Proxy = http.ProxyURL(u)
	code, err := request(context.Background(), c, "HEAD", "https://example.invalid", "", nil, nil, nil)
	if code != 407 || err != diagnostic("proxy_failure") {
		t.Fatal("incorrect proxy refusal")
	}
}
