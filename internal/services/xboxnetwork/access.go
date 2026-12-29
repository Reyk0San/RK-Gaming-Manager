package xboxnetwork

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const identityURL = "https://login.microsoftonline.com/consumers/oauth2/v2.0/"
const maxResponse = 1 << 20

var clientIDPattern = regexp.MustCompile("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")
var userCodePattern = regexp.MustCompile("^[A-Z0-9-]{4,24}$")
var numericClaim = regexp.MustCompile("^[0-9]{1,20}$")

// CheckProfileAccess verifies the configured client's delegated retail profile
// access. The caller displays the short-lived user code in the local terminal.
func CheckProfileAccess(ctx context.Context, clientID string, showCode func(string, string) error) error {
	return checkProfileAccess(ctx, secureClient(), clientID, showCode)
}

func request(ctx context.Context, client *http.Client, method, endpoint, contentType string, body io.Reader, headers http.Header, dst any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, errors.New("invalid Xbox request")
	}
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, code, err := send(client, req)
	if err != nil {
		return code, err
	}
	defer resp.Body.Close()
	if code == 429 {
		return code, rateLimitDelay(resp.Header.Get("Retry-After"))
	}
	// OAuth polling uses HTTP 400 for pending consent. Decode only that
	// endpoint's structured result. Never include provider text in an error.
	if resp.StatusCode != 200 && (endpoint != identityURL+"token" || resp.StatusCode != 400) {
		if endpoint == identityURL+"devicecode" || endpoint == identityURL+"token" {
			var payload struct {
				Error string `json:"error"`
			}
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
			if readErr == nil && json.Unmarshal(data, &payload) == nil {
				switch payload.Error {
				case "invalid_client", "invalid_scope", "unauthorized_client", "access_denied", "invalid_grant", "invalid_request", "expired_token", "temporarily_unavailable":
					return resp.StatusCode, diagnostic(payload.Error)
				}
			}
		}
		if req.URL.Host == "titlehub.xboxlive.com" {
			switch resp.StatusCode {
			case 400:
				var rejection struct{ Code string }
				data, readErr := io.ReadAll(io.LimitReader(resp.Body, 8192))
				if readErr != nil || json.Unmarshal(data, &rejection) != nil {
					return code, diagnostic("bad_request_unspecified")
				}
				switch strings.ToLower(rejection.Code) {
				case "invalidargument", "invalidparameter":
					return code, diagnostic("invalid_parameters")
				case "unsupportedcontractversion", "invalidcontractversion":
					return code, diagnostic("contract_version_rejected")
				}
				return code, diagnostic("bad_request_unspecified")
			case 401, 403:
				return code, diagnostic("access_denied")
			}
		}
		return resp.StatusCode, fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return resp.StatusCode, classify(err, false)
	}
	if len(data) > maxResponse || json.Unmarshal(data, dst) != nil {
		return resp.StatusCode, diagnostic("invalid_json_response")
	}
	return resp.StatusCode, nil
}

// Only exact device-flow destinations may accompany a user code in the terminal.
func validVerificationURI(uri string) bool {
	switch uri {
	case "https://www.microsoft.com/link", "https://microsoft.com/link",
		"https://microsoft.com/devicelogin", "https://www.microsoft.com/devicelogin":
		return true
	}
	return false
}

func checkProfileAccess(ctx context.Context, client *http.Client, clientID string, showCode func(string, string) error) error {
	return runAccess(ctx, client, clientID, showCode, nil)
}

func runAccess(ctx context.Context, client *http.Client, clientID string, showCode func(string, string) error, report Report) error {
	if !clientIDPattern.MatchString(clientID) {
		report.record("oauth", 0, "ERROR", "invalid client configuration")
		return errors.New("set the client ID of your own Microsoft public client application")
	}
	var grant struct {
		Code     string `json:"device_code"`
		URI      string `json:"verification_uri"`
		UserCode string `json:"user_code"`
		Expires  int    `json:"expires_in"`
		Interval int    `json:"interval"`
	}
	form := url.Values{"client_id": {clientID}, "scope": {"XboxLive.signin"}}
	if report != nil {
		form.Set("scope", "XboxLive.signin XboxLive.offline_access")
	}
	if code, err := request(ctx, client, "POST", identityURL+"devicecode", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil, &grant); err != nil {
		report.failure("oauth", code, err)
		return fmt.Errorf("device authorization: %w", err)
	}
	if !validVerificationURI(grant.URI) || grant.Code == "" || !userCodePattern.MatchString(grant.UserCode) || grant.Expires <= 0 || grant.Expires > 3600 || grant.Interval < 0 || grant.Interval > grant.Expires {
		report.record("oauth", 200, "ERROR", "invalid device challenge")
		return errors.New("invalid device challenge")
	}
	if err := showCode(grant.URI, grant.UserCode); err != nil {
		return err
	}
	interval := grant.Interval
	if interval == 0 {
		interval = 5
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(grant.Expires)*time.Second)
	defer cancel()
	form = url.Values{"client_id": {clientID}, "device_code": {grant.Code}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}
	for attempt := 0; attempt < 120; attempt++ {
		timer := time.NewTimer(time.Duration(interval) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			report.record("oauth", 0, "ERROR", "cancelled or expired")
			return ctx.Err()
		case <-timer.C:
		}
		var result struct {
			Access  string `json:"access_token"`
			Error   string `json:"error"`
			Refresh string `json:"refresh_token"`
		}
		status, err := request(ctx, client, "POST", identityURL+"token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil, &result)
		if err != nil {
			report.failure("oauth", status, err)
			return fmt.Errorf("microsoft token exchange: %w", err)
		}
		if status == 200 && result.Access != "" && result.Error == "" {
			report.record("oauth", status, "PASS", "consent completed")
			if report != nil && result.Refresh != "" {
				form := url.Values{"client_id": {clientID}, "grant_type": {"refresh_token"}, "refresh_token": {result.Refresh}}
				var renewed struct {
					Access  string `json:"access_token"`
					Refresh string `json:"refresh_token"`
					Error   string `json:"error"`
				}
				code, e := request(ctx, client, "POST", identityURL+"token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), nil, &renewed)
				if e != nil || code != 200 || renewed.Access == "" {
					report.failure("refresh", code, e)
					if renewed.Error == "invalid_grant" {
						report.record("refresh", code, "DENIED", "grant refused")
						return errors.New("refresh grant refused")
					}
					if code == 429 || code == 401 || code == 403 {
						return errors.New("refresh request stopped")
					}
				} else {
					result.Access = renewed.Access
					report.record("refresh", code, "PASS", "new access token received")
					if renewed.Refresh != "" && renewed.Refresh != result.Refresh {
						report.record("rotation", code, "PASS", "replacement observed")
					} else {
						report.record("rotation", code, "PARTIAL", "no distinct replacement observed")
					}
				}
			} else if report != nil {
				report.record("refresh", status, "UNAVAILABLE", "no refresh token issued")
			}
			return verifyProfile(ctx, client, result.Access, report)
		}
		switch result.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5
		default:
			switch result.Error {
			case "authorization_declined", "access_denied", "invalid_grant":
				report.record("oauth", status, "DENIED", "consent or grant refused")
			case "invalid_scope", "unauthorized_client":
				report.record("oauth", status, "UNAVAILABLE", "scope or client flow unavailable")
			default:
				report.record("oauth", status, "ERROR", "device grant failed or expired")
			}
			return errors.New("microsoft authorization expired or was refused")
		}
	}
	report.record("oauth", 0, "PARTIAL", "polling limit reached")
	return errors.New("device polling limit reached")
}

type xboxToken struct {
	Token         string
	DisplayClaims struct {
		XUI []struct {
			Hash string `json:"uhs"`
			XUID string `json:"xid"`
		} `json:"xui"`
	}
}

func exchange(ctx context.Context, client *http.Client, endpoint, party string, properties map[string]any) (xboxToken, int, error) {
	var token xboxToken
	body, err := json.Marshal(map[string]any{"Properties": properties, "RelyingParty": party, "TokenType": "JWT"})
	if err != nil {
		return token, 0, errors.New("invalid Xbox token request")
	}
	code, err := request(ctx, client, "POST", endpoint, "application/json", bytes.NewReader(body), http.Header{"X-Xbl-Contract-Version": {"1"}}, &token)
	if err == nil && token.Token == "" {
		err = errors.New("missing Xbox token")
	}
	return token, code, err
}

func verifyXboxProfile(ctx context.Context, client *http.Client, access string) error {
	return verifyProfile(ctx, client, access, nil)
}
func verifyProfile(ctx context.Context, client *http.Client, access string, report Report) error {
	return readIdentity(ctx, client, access, report, nil)
}

func readIdentity(ctx context.Context, client *http.Client, access string, report Report, identity *sessionIdentity) error {
	return readSessionIdentity(ctx, client, access, report, identity, false)
}
func readSessionIdentity(ctx context.Context, client *http.Client, access string, report Report, identity *sessionIdentity, profileFresh bool) error {
	user, code, err := exchange(ctx, client, "https://user.auth.xboxlive.com/user/authenticate", "http://auth.xboxlive.com", map[string]any{"AuthMethod": "RPS", "SiteName": "user.auth.xboxlive.com", "RpsTicket": "d=" + access})
	if err != nil {
		report.failure("user_token", code, err)
		return fmt.Errorf("xbox user token: %w", err)
	}
	report.record("user_token", code, "PASS", "token issued")
	token, code, err := exchange(ctx, client, "https://xsts.auth.xboxlive.com/xsts/authorize", "http://xboxlive.com", map[string]any{"SandboxId": "RETAIL", "UserTokens": []string{user.Token}})
	if err != nil {
		report.failure("xsts", code, err)
		return fmt.Errorf("retail XSTS: %w", err)
	}
	report.record("xsts", code, "PASS", "retail token issued")
	report.record("identity", code, "PARTIAL", "identity not confirmed")
	if len(token.DisplayClaims.XUI) != 1 {
		return errors.New("missing Xbox account claim")
	}
	account := token.DisplayClaims.XUI[0]
	if !numericClaim.MatchString(account.Hash) || !numericClaim.MatchString(account.XUID) {
		return errors.New("invalid or unavailable Xbox account identity")
	}
	if len(user.DisplayClaims.XUI) > 0 && (len(user.DisplayClaims.XUI) != 1 || user.DisplayClaims.XUI[0].Hash != account.Hash) {
		report.record("identity", code, "ERROR", "inconsistent identity claims")
		return errors.New("inconsistent Xbox identity claims")
	}
	if profileFresh && identity != nil && report == nil {
		identity.xuid, identity.header = account.XUID, "XBL3.0 x="+account.Hash+";"+token.Token
		return nil
	}
	var profile struct {
		Users []struct {
			ID       string
			Settings []struct{ Id, Value string }
		} `json:"profileUsers"`
	}
	code, err = request(ctx, client, "GET", "https://profile.xboxlive.com/users/xuid("+account.XUID+")/profile/settings?settings=Gamertag,GameDisplayPicRaw,Gamerscore", "", nil, http.Header{"Authorization": {"XBL3.0 x=" + account.Hash + ";" + token.Token}, "X-Xbl-Contract-Version": {"3"}}, &profile)
	if err != nil {
		report.failure("identity", code, err)
		return fmt.Errorf("xbox profile: %w", err)
	}
	if len(profile.Users) != 1 || profile.Users[0].ID != account.XUID {
		report.record("identity", code, "ERROR", "profile identity mismatch")
		return errors.New("xbox profile did not match the authorized account")
	}
	report.record("identity", code, "PASS", "profile matches XSTS identity")
	if identity != nil {
		identity.xuid, identity.header = account.XUID, "XBL3.0 x="+account.Hash+";"+token.Token
		for _, field := range profile.Users[0].Settings {
			switch field.Id {
			case "Gamertag":
				identity.Profile.Gamertag = field.Value
			case "Gamerscore":
				if n, e := strconv.ParseUint(field.Value, 10, 63); e == nil {
					identity.Profile.Gamerscore = &n
				}
			case "GameDisplayPicRaw":
				if u, e := url.Parse(field.Value); e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && (strings.HasSuffix(u.Hostname(), ".xboxlive.com") || strings.HasSuffix(u.Hostname(), ".xboxservices.com")) {
					u.RawQuery = ""
					u.Fragment = ""
					identity.Profile.Avatar = u.String()
				}
			}
		}
	}
	if report != nil {
		for _, field := range []string{"gamertag", "avatar", "global_score"} {
			report.record(field, code, "UNAVAILABLE", "setting absent")
		}
		for _, setting := range profile.Users[0].Settings {
			switch setting.Id {
			case "Gamertag":
				if setting.Value != "" {
					report.record("gamertag", code, "PASS", "present")
				}
			case "GameDisplayPicRaw":
				if u, e := url.Parse(setting.Value); e == nil && u.Scheme == "https" && u.Host != "" {
					report.record("avatar", code, "PASS", "HTTPS image reference present")
				}
			case "Gamerscore":
				if numericClaim.MatchString(setting.Value) {
					report.record("global_score", code, "PASS", "numeric score present")
				}
			}
		}
		probeTitles(ctx, client, report, account.XUID, "XBL3.0 x="+account.Hash+";"+token.Token)
		return ctx.Err()
	}
	return nil
}
