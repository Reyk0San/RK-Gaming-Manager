package xboxnetwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestQualificationReadsAndAnonymizes(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host {
		case "titlehub.xboxlive.com":
			body = `{"pagingInfo":{"totalRecords":1},"titles":[{"titleId":"99","type":"Game","devices":["XboxOne"],"serviceConfigId":"11111111-1111-4111-8111-111111111111","productId":"9ABCDEF12345"}]}`
		case "achievements.xboxlive.com":
			switch {
			case strings.HasSuffix(req.URL.Path, "/history/titles"):
				body = `{"pagingInfo":{"totalRecords":1},"titles":[{"titleId":99}]}`
			case req.URL.Query().Get("continuationToken") == "":
				body = `{"pagingInfo":{"continuationToken":"sensitive-cursor"},"achievements":[{"id":"private-id","serviceConfigId":"11111111-1111-4111-8111-111111111111","titleAssociations":[{"id":99}],"progressState":"Achieved","progression":{"timeUnlocked":"2020-01-02T03:04:05Z"},"rewards":[{"type":"Gamerscore","value":"20"}],"isSecret":true,"description":"hidden-description"}]}`
			default:
				body = `{"achievements":[],"pagingInfo":{"totalRecords":1}}`
			}
		case "userstats.xboxlive.com":
			body = `{"statlistscollection":[{"stats":[{"xuid":"42","scid":"11111111-1111-4111-8111-111111111111","name":"MinutesPlayed","value":"0"}]}]}`
		case "www.xbox.com":
			if req.Method != "HEAD" || req.URL.Path != "/fr-FR/games/store/-/9ABCDEF12345" || req.Header.Get("Authorization") != "" {
				t.Fatal("incorrect localized link probe")
			}
		case "displaycatalog.mp.microsoft.com":
			if req.Header.Get("Authorization") != "" || req.URL.Query().Get("market") != "FR" {
				t.Fatal("incorrect public catalog request")
			}
			body = `{"Products":[]}`
		default:
			t.Fatal("unexpected service")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	r := newReport()
	probeTitles(context.Background(), c, r, "42", "fixture-credential")
	for _, name := range []string{"history", "achievement_titles", "achievement_pagination", "achievements", "statistics_1", "store_link"} {
		if r[name].Status != "PASS" {
			t.Fatal(name, r[name])
		}
	}
	if r["achievements"].Counts["observed_earned_points"] != 20 || r["store_fr"].Status != "UNAVAILABLE" || r["statistics_1"].Diagnostic != "explicit zero minutes" {
		t.Fatal(r)
	}
	raw, _ := json.Marshal(r)
	for _, secret := range []string{"fixture-credential", "sensitive-cursor", "hidden-description", "private-id", "9ABCDEF12345", "11111111-1111"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("report leaked provider data")
		}
	}
}
func TestProbeRateLimitStopsRequests(t *testing.T) {
	calls := 0
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("private detail"))}, nil
	})}
	r := newReport()
	probeTitles(context.Background(), c, r, "42", "fixture")
	if calls != 1 || r["history"].Status != "RATE LIMITED" || r["achievement_titles"].Status != "NOT TESTED" {
		t.Fatal(calls, r)
	}
}
func TestFullRefreshRotationAndAuthRefusal(t *testing.T) {
	calls := 0
	c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		status := 200
		body := ""
		switch calls {
		case 1:
			body = `{"device_code":"fixture-device","verification_uri":"https://www.microsoft.com/link","user_code":"TEST-ONLY","interval":1,"expires_in":10}`
		case 2:
			body = `{"access_token":"fixture-initial","refresh_token":"fixture-refresh"}`
		case 3:
			if err := req.ParseForm(); err != nil || req.Form.Get("grant_type") != "refresh_token" {
				t.Fatal("refresh not attempted")
			}
			body = `{"access_token":"fixture-new","refresh_token":"fixture-rotated"}`
		case 4:
			data, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(data), "d=fixture-new") {
				t.Fatal("new token not used")
			}
			status = 403
		default:
			t.Fatal("continued after authorization refusal")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	r := newReport()
	err := runAccess(context.Background(), c, "11111111-1111-4111-8111-111111111111", func(string, string) error { return nil }, r)
	if err == nil || r["user_token"].Status != "DENIED" || r["refresh"].Status != "PASS" || r["rotation"].Status != "PASS" || r["history"].Status != "NOT TESTED" {
		t.Fatal(r)
	}
}

func TestRepeatedContinuationStopsWithPartialCoverage(t *testing.T) {
	calls := 0
	c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "titlehub.xboxlive.com" {
			t.Fatal("continuation changed origin")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"titles":[],"pagingInfo":{"continuationToken":"https://other.invalid/private"}}`))}, nil
	})}
	p := probes{ctx: context.Background(), client: c, report: newReport(), auth: "local-fixture"}
	_, complete := p.pages("history", "history_pagination", "https://titlehub.xboxlive.com/history", url.Values{}, false)
	if calls != 2 || complete || p.report["history_pagination"].Diagnostic != "repeated cursor" {
		t.Fatal(calls, p.report)
	}
}

func TestAbsentMinutesDoNotBecomeZero(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"statlistscollection":[]}`))}, nil
	})}
	p := probes{ctx: context.Background(), client: c, report: newReport()}
	p.minutes("statistics_1", "42", "11111111-1111-4111-8111-111111111111")
	if p.report["statistics_1"].Status != "UNAVAILABLE" {
		t.Fatal(p.report)
	}
}

func TestPageCoverage(t *testing.T) {
	for _, tc := range []struct {
		reason string
		pages  []string
		rows   int
	}{
		{"pagination complete", []string{`{"titles":[{"titleId":1}],"pagingInfo":{"continuationToken":"next","totalRecords":2}}`, `{"titles":[{"titleId":"2"}],"pagingInfo":{"totalRecords":2}}`}, 2},
		{"duplicate rows", []string{`{"titles":[{"titleId":1}],"pagingInfo":{"continuationToken":"next"}}`, `{"titles":[{"titleId":"1"},{"titleId":"2"}],"pagingInfo":{}}`}, 2},
		{"qualification page limit", []string{`{"titles":[],"pagingInfo":{"continuationToken":"one"}}`, `{"titles":[],"pagingInfo":{"continuationToken":"two"}}`, `{"titles":[],"pagingInfo":{"continuationToken":"three"}}`}, 0},
		{"invalid cursor", []string{`{"titles":[],"pagingInfo":{"continuationToken":42}}`}, 0},
		{"inconsistent page", []string{`{"titles":[],"pagingInfo":{"totalRecords":1}}`}, 0},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			calls := 0
			c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				if calls >= len(tc.pages) {
					t.Fatal("excess request")
				}
				body := tc.pages[calls]
				calls++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			p := probes{ctx: context.Background(), client: c, report: newReport()}
			rows, complete := p.pages("history", "history_pagination", "https://titlehub.xboxlive.com/history", url.Values{}, false)
			if complete != (tc.reason == "pagination complete") || p.report["history_pagination"].Diagnostic != tc.reason || calls != len(tc.pages) || len(rows) != tc.rows {
				t.Fatal(p.report, calls, len(rows))
			}
		})
	}
}

func TestHistoryFailureKeepsIndependentTitleMetadata(t *testing.T) {
	const prefix = "11111111-1111-4111-8111-11111111111"
	stats := 0
	c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		code, body := 200, ""
		switch req.URL.Host {
		case "titlehub.xboxlive.com":
			if req.Method != "GET" || req.URL.Path != "/users/xuid(42)/titles/titlehistory/decoration/achievement,image,scid" || req.URL.RawQuery != "maxItems=25" || req.Header.Get("Authorization") != "XBL3.0 x=7;fixture" || req.Header.Get("x-xbl-contract-version") != "2" || req.Header.Get("Accept-Language") == "" {
				t.Fatal("incorrect history request")
			}
			code, body = 400, `{"code":"InvalidArgument","message":"PRIVATE"}`
		case "achievements.xboxlive.com":
			if strings.HasSuffix(req.URL.Path, "/history/titles") {
				body = fmt.Sprintf(`{"titles":[{"titleId":1,"serviceConfigId":"%s1","platform":"XboxSeries","productId":"9ABCDEF12345"},{"titleId":2,"serviceConfigId":"%s2"},{"titleId":3,"serviceConfigId":"%s3"}],"pagingInfo":{}}`, prefix, prefix, prefix)
			} else {
				body = `{"achievements":[],"pagingInfo":{}}`
			}
		case "userstats.xboxlive.com":
			stats++
			if !strings.Contains(req.URL.Path, prefix+strconv.Itoa(stats)+"/") {
				t.Fatal("wrong title mapping")
			}
			body = `{"statlistscollection":[]}`
		case "www.xbox.com":
			if req.Method != "HEAD" || req.URL.Path != "/fr-FR/games/store/-/9ABCDEF12345" || req.Header.Get("Authorization") != "" {
				t.Fatal("incorrect localized link probe")
			}
		case "displaycatalog.mp.microsoft.com":
			if req.URL.Query().Get("market") != "FR" || req.Header.Get("Authorization") != "" {
				t.Fatal("invalid catalogue request")
			}
			body = `{"Products":[{"ProductId":"9ABCDEF12345"}]}`
		default:
			t.Fatal("unexpected service")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	r := newReport()
	probeTitles(context.Background(), c, r, "42", "XBL3.0 x=7;fixture")
	if r["history"].Diagnostic != "invalid_parameters" || stats != 2 || r["store_fr"].Status != "PASS" || r["statistics_2"].Status != "UNAVAILABLE" || r["platforms"].Status != "PASS" {
		t.Fatal(r)
	}
}

func TestHistoryRejectionDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		status     int
		code, want string
	}{
		{400, "InvalidContractVersion", "contract_version_rejected"}, {400, "Unrecognized_PRIVATE", "bad_request_unspecified"}, {403, "PRIVATE", "access_denied"},
	} {
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"code":%q,"message":"PRIVATE"}`, tc.code)))}, nil
		})}
		code, err := request(context.Background(), client, "GET", "https://titlehub.xboxlive.com/history", "", nil, nil, nil)
		if code != tc.status || err != diagnostic(tc.want) {
			t.Fatal("incorrect rejection classification")
		}
	}
}

func TestAchievementPaginationCountsOnceAndStopsOnRateLimit(t *testing.T) {
	const row = `{"serviceConfigId":"11111111-1111-4111-8111-111111111111","id":"one","progressState":"Achieved","titleAssociations":[{"id":42}],"rewards":[{"type":"Gamerscore","value":"20"}]}`
	for _, limited := range []bool{false, true} {
		calls := 0
		c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			body := `{"achievements":[` + row + `],"pagingInfo":{"continuationToken":"next"}}`
			code := 200
			if calls == 2 {
				if req.URL.Query().Get("continuationToken") != "next" {
					t.Fatal("missing cursor")
				}
				body = `{"achievements":[` + row + `],"pagingInfo":{"totalRecords":1}}`
				if limited {
					code = 429
				}
			}
			if calls > 2 {
				t.Fatal("unexpected page")
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		p := probes{ctx: context.Background(), client: c, report: newReport()}
		rows, complete := p.pages("achievements", "achievement_pagination", "https://achievements.xboxlive.com/list", url.Values{}, true)
		summarizeAchievements(p.report, rows, "42", complete)
		if complete || len(rows) != 1 || p.report["achievements"].Counts["observed_earned_points"] != 20 || p.stopped != limited {
			t.Fatal(p.report)
		}
		if limited && p.report["achievement_pagination"].Status != "RATE LIMITED" || !limited && p.report["achievement_pagination"].Diagnostic != "duplicate rows" {
			t.Fatal(p.report)
		}
	}
}
