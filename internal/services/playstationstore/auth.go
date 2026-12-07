package playstationstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Sony's existing public mobile client is used for exchanging a user-provided
// session cookie. The exchange stops when Sony requires interactive sign-in.
const (
	oauthRedirect     = "com.scee.psxandroid.scecompcall://redirect"
	oauthClientID     = "09515159-7237-4370-9b40-3806e67c0891"
	oauthClientSecret = "ucPjka5tntB2KqsP"
	oauthScope        = "psn:mobile.v2.core psn:clientapp"
)

var npssoPattern = regexp.MustCompile(`^[A-Za-z0-9]{64}$`)

type session struct {
	secrets []string
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

type responseStatus int

func (status responseStatus) Error() string { return fmt.Sprintf("PSN HTTP %d", status) }

func (c *Client) startSession(ctx context.Context, npsso string) (session, error) {
	if c.authFn != nil {
		token, err := c.authFn(ctx, npsso)
		return session{Access: token}, err
	}
	if !npssoPattern.MatchString(npsso) {
		return session{}, ErrInvalidNPSSOToken
	}
	query := url.Values{
		"access_type": {"offline"}, "client_id": {oauthClientID},
		"redirect_uri": {oauthRedirect}, "response_type": {"code"}, "scope": {oauthScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.authURL+"/authorize?"+query.Encode(), nil)
	if err != nil {
		return session{}, errors.New("PSN authorization request failed")
	}
	req.AddCookie(&http.Cookie{Name: "npsso", Value: npsso})
	resp, err := c.do(req)
	if err != nil {
		return session{}, errors.New("PSN authorization unavailable")
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return session{}, ErrInvalidNPSSOToken
	}
	if resp.StatusCode != http.StatusFound {
		return session{}, responseStatus(resp.StatusCode)
	}
	callback, err := resp.Location()
	if err != nil || callback.Scheme != "com.scee.psxandroid.scecompcall" || callback.Host != "redirect" ||
		callback.Query().Get("error") != "" || callback.Query().Get("code") == "" {
		return session{}, ErrInvalidNPSSOToken
	}
	tokens, err := c.exchange(ctx, url.Values{
		"grant_type": {"authorization_code"}, "redirect_uri": {oauthRedirect},
		"code": {callback.Query().Get("code")},
	})
	tokens.secrets = []string{npsso}
	return tokens, err
}

func (c *Client) exchange(ctx context.Context, values url.Values) (session, error) {
	values.Set("token_format", "jwt")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authURL+"/token", strings.NewReader(values.Encode()))
	if err != nil {
		return session{}, errors.New("PSN token request failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(oauthClientID, oauthClientSecret)
	resp, err := c.do(req)
	if err != nil {
		return session{}, errors.New("PSN token service unavailable")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return session{}, ErrInvalidNPSSOToken
	}
	if resp.StatusCode != http.StatusOK {
		return session{}, responseStatus(resp.StatusCode)
	}
	var tokens session
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tokens); err != nil || tokens.Access == "" {
		return session{}, errors.New("invalid PSN token response")
	}
	return tokens, nil
}

// Refresh only within the running sync. The encrypted NPSSO configuration
// remains the durable credential, so concurrent jobs cannot overwrite tokens.
func (c *Client) withSession(ctx context.Context, tokens *session, request func(context.Context, string) error) error {
	requestWithSecrets := func() error {
		secrets := append(append([]string(nil), tokens.secrets...), tokens.Access, tokens.Refresh)
		return request(context.WithValue(ctx, psnSecretsKey{}, secrets), tokens.Access)
	}
	err := requestWithSecrets()
	if !errors.Is(err, responseStatus(http.StatusUnauthorized)) {
		return err
	}
	if tokens.Refresh == "" {
		return ErrInvalidNPSSOToken
	}
	next, err := c.exchange(ctx, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {tokens.Refresh}, "scope": {oauthScope},
	})
	if err != nil {
		return err
	}
	if next.Refresh == "" {
		next.Refresh = tokens.Refresh
	}
	next.secrets = append(tokens.secrets, tokens.Access, tokens.Refresh)
	*tokens = next
	if err := requestWithSecrets(); errors.Is(err, responseStatus(http.StatusUnauthorized)) {
		return ErrInvalidNPSSOToken
	} else {
		return err
	}
}
