package xboxnetwork

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestQualificationReadsAndAnonymizes(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host {
		case "titlehub.xboxlive.com":
			body = `{"titles":[{"titleId":"99","type":"Game","devices":["XboxOne"],"serviceConfigId":"11111111-1111-4111-8111-111111111111","productId":"9ABCDEF12345"}]}`
		case "achievements.xboxlive.com":
			switch {
			case strings.HasSuffix(req.URL.Path, "/history/titles"):
				body = `{"titles":[{"titleId":99}]}`
			case req.URL.Query().Get("continuationToken") == "":
				body = `{"pagingInfo":{"continuationToken":"sensitive-cursor"},"achievements":[{"id":"private-id","serviceConfigId":"11111111-1111-4111-8111-111111111111","titleAssociations":[{"id":99}],"progressState":"Achieved","progression":{"timeUnlocked":"2020-01-02T03:04:05Z"},"rewards":[{"type":"Gamerscore","value":"20"}],"isSecret":true,"description":"hidden-description"}]}`
			default:
				body = `{"achievements":[],"pagingInfo":{"totalRecords":1}}`
			}
		case "userstats.xboxlive.com":
			body = `{"statlistscollection":[{"stats":[{"xuid":"42","scid":"11111111-1111-4111-8111-111111111111","name":"MinutesPlayed","value":"0"}]}]}`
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
			body = `{"device_code":"fixture-device","user_code":"TEST-ONLY","interval":1,"expires_in":10}`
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
	err := runAccess(context.Background(), c, "11111111-1111-4111-8111-111111111111", func(string) error { return nil }, r)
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
	if calls != 2 || complete || p.report["history_pagination"].Status != "PARTIAL" {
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
