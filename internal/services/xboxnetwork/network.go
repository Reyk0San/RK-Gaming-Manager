package xboxnetwork

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// diagnostic is an allow-listed label. Never wrap transport errors returned
// by net/http: they may carry a URL, a proxy credential or provider text.
type diagnostic string

func (d diagnostic) Error() string { return string(d) }

func classify(err error, handshakeFailed bool) diagnostic {
	var dns *net.DNSError
	var op *net.OpError
	var rootErr x509.SystemRootsError
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var verify *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var protocol *http.ProtocolError //nolint:staticcheck // SA1019: retain classification of legacy HTTP protocol errors
	var timeout net.Error
	var known diagnostic
	switch {
	case errors.As(err, &known):
		return known
	case errors.Is(err, context.Canceled):
		return "context_cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "connection_timeout"
	case errors.As(err, &op) && op.Op == "proxyconnect":
		return "proxy_failure"
	case errors.As(err, &dns):
		return "dns_failure"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.As(err, &rootErr):
		return "trust_store_unavailable"
	case errors.As(err, &unknown):
		return "tls_unknown_authority"
	case errors.As(err, &invalid), errors.As(err, &host), errors.As(err, &verify):
		return "tls_certificate_invalid"
	case errors.As(err, &record), errors.As(err, &alert), handshakeFailed:
		return "tls_handshake_failure"
	case errors.As(err, &protocol), errors.Is(err, io.ErrUnexpectedEOF):
		return "http_protocol_error"
	}
	// The standard HTTP and HTTP/2 parsers also return unexported errors.
	for _, fragment := range []string{"malformed HTTP response", "malformed HTTP status", "HTTP/1.x transport connection broken", "http2:", "http2 stream closed"} {
		if strings.Contains(err.Error(), fragment) {
			return "http_protocol_error"
		}
	}
	return "transport_error"
}

type proxyStatus int

func (proxyStatus) Error() string { return "proxy_failure" }

func send(client *http.Client, req *http.Request) (*http.Response, int, error) {
	// Trace is request-local. Transport callbacks may run after cancellation.
	var handshakeFailed atomic.Bool
	trace := &httptrace.ClientTrace{TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
		if err != nil {
			handshakeFailed.Store(true)
		}
	}}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	code := 0
	if resp != nil {
		code = resp.StatusCode
	}
	if err != nil {
		var status proxyStatus
		if errors.As(err, &status) {
			return nil, int(status), diagnostic("proxy_failure")
		}
		return nil, code, classify(err, handshakeFailed.Load())
	}
	switch code {
	case 301, 302, 303, 307, 308:
		defer resp.Body.Close()
		return nil, code, diagnostic("redirect_refused")
	case 407:
		defer resp.Body.Close()
		return nil, code, diagnostic("proxy_failure")
	}
	return resp, code, nil
}

// DiagnoseNetwork does not create an OAuth challenge. Direct checks and the
// application HTTP path are independent so a proxy-only network is visible.
func DiagnoseNetwork(ctx context.Context) Report {
	const host = "login.microsoftonline.com"
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	r := Report{}
	check := func(name string, fn func(context.Context) error) {
		step, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		if err := fn(step); err != nil {
			r.failure(name, 0, classify(err, false))
			return
		}
		r.record(name, 0, "PASS", "available")
	}
	check("trust_store", func(context.Context) error {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			return diagnostic("trust_store_unavailable")
		}
		return nil
	})
	check("dns", func(ctx context.Context) error { _, err := net.DefaultResolver.LookupHost(ctx, host); return err })
	addr := net.JoinHostPort(host, "443")
	dial := &net.Dialer{Timeout: 4 * time.Second}
	check("tcp_443", func(ctx context.Context) error {
		c, err := dial.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		return c.Close()
	})
	check("tls", func(ctx context.Context) error {
		c, err := dial.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		defer c.Close()
		conn := tls.Client(c, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := conn.HandshakeContext(ctx); err != nil {
			return classify(err, true)
		}
		return nil
	})
	client := secureClient()
	defer client.CloseIdleConnections()
	for _, target := range []struct{ name, endpoint string }{{"https_discovery", "https://login.microsoftonline.com/consumers/v2.0/.well-known/openid-configuration"}, {"https_device_endpoint", identityURL + "devicecode"}} {
		step, done := context.WithTimeout(ctx, 5*time.Second)
		req, requestErr := http.NewRequestWithContext(step, http.MethodHead, target.endpoint, nil)
		if requestErr != nil {
			r.failure(target.name, 0, diagnostic("transport_error"))
			done()
			continue
		}
		proxy, err := http.ProxyFromEnvironment(req)
		if err != nil {
			r.record("http_route", 0, "ERROR", "proxy_failure")
		} else if proxy != nil {
			r.record("http_route", 0, "PASS", "proxy configured")
		} else {
			r.record("http_route", 0, "PASS", "direct")
		}
		resp, code, err := send(client, req)
		if err != nil {
			r.failure(target.name, code, err)
		} else {
			if closeErr := resp.Body.Close(); closeErr != nil {
				r.failure(target.name, code, diagnostic("transport_error"))
			} else {
				r.record(target.name, code, "PASS", "HTTP response received")
			}
		}
		done()
	}
	return r
}
