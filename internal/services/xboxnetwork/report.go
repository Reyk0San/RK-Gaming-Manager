package xboxnetwork

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Result contains only local labels, status codes and aggregate measurements.
// Provider payloads, identifiers, names, URLs and errors never enter a report.
type Result struct {
	Status     string         `json:"status"`
	HTTP       int            `json:"http,omitempty"`
	Diagnostic string         `json:"diagnostic,omitempty"`
	Counts     map[string]int `json:"counts,omitempty"`
}

type Report map[string]Result

func newReport() Report {
	r := Report{}
	for _, name := range []string{"oauth", "user_token", "xsts", "identity", "refresh", "rotation", "gamertag", "avatar", "global_score", "history", "history_pagination", "achievement_titles", "achievements", "achievement_pagination", "statistics_1", "statistics_2", "store_link", "store_fr", "achievement_states", "unlock_dates", "achievement_score", "achievement_rarity", "secret_flags", "title_ids", "product_ids", "scids", "platforms", "ownership", "game_pass"} {
		r[name] = Result{Status: "NOT TESTED"}
	}
	for _, name := range []string{"ownership", "game_pass"} {
		r[name] = Result{Status: "UNAVAILABLE", Diagnostic: "publisher entitlement access is not configured"}
	}
	return r
}

func (r Report) record(name string, code int, status, diagnostic string) {
	if r != nil {
		r[name] = Result{Status: status, HTTP: code, Diagnostic: diagnostic}
	}
}

func (r Report) failure(name string, code int, err error) {
	status := "ERROR"
	switch code {
	case 401, 403:
		status = "DENIED"
	case 404:
		status = "UNAVAILABLE"
	case 429:
		status = "RATE LIMITED"
	}
	detail := "request failed or response invalid"
	var d diagnostic
	if errors.As(err, &d) {
		detail = d.Error()
	}
	r.record(name, code, status, detail)
}

type qualificationTitleKey struct{}

// QualifyTitle samples the requested Xbox Title ID without returning it in
// the report. An empty selection uses the first available achievement title.
func QualifyTitle(ctx context.Context, id, title string, show func(string, string) error) (Report, error) {
	if title != "" && !numericClaim.MatchString(title) {
		return newReport(), errors.New("invalid Xbox title selection")
	}
	return Qualify(context.WithValue(ctx, qualificationTitleKey{}, title), id, show)
}

func Qualify(ctx context.Context, id string, show func(string, string) error) (Report, error) {
	r := newReport()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	err := runAccess(ctx, secureClient(), id, show, r)
	return r, err
}

func secureClient() *http.Client {
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 10 * time.Second,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
			if resp.StatusCode != http.StatusOK {
				return proxyStatus(resp.StatusCode)
			}
			return nil
		},
	}
	return &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
