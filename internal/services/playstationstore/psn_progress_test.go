package playstationstore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/time/rate"
)

func TestPSNSessionRefreshAndInteractiveSignIn(t *testing.T) {
	ctx := context.Background()
	if _, err := NewClient().startSession(ctx, strings.Repeat(";", 64)); !errors.Is(err, ErrInvalidNPSSOToken) {
		t.Fatal("invalid NPSSO cookie accepted")
	}
	var tokenRequests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			if r.URL.Query().Has("no_captcha") {
				t.Error("authorization disables a Sony challenge")
			}
			cookie, _ := r.Cookie("npsso")
			if cookie == nil || cookie.Value == strings.Repeat("x", 64) {
				w.Header().Set("Location", "https://example.test/interactive")
			} else {
				w.Header().Set("Location", oauthRedirect+"?code=fixture-code")
			}
			w.WriteHeader(http.StatusFound)
		case "/token":
			tokenRequests++
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				fmt.Fprint(w, `{"access_token":"initial","refresh_token":"refresh-fixture"}`)
			case "refresh_token":
				if r.Form.Get("refresh_token") != "refresh-fixture" {
					t.Error("wrong refresh token")
				}
				fmt.Fprint(w, `{"access_token":"refreshed"}`)
			default:
				t.Error("unexpected grant")
			}
		case "/request":
			if r.Header.Get("Authorization") == "Bearer initial" {
				http.Error(w, "provider may reflect secret material", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Error("followed interactive redirect")
		}
	}))
	defer srv.Close()
	client := NewClient()
	client.authURL, client.httpClient = srv.URL, srv.Client()
	client.limiter = rate.NewLimiter(rate.Inf, 1)
	if _, err := client.startSession(ctx, strings.Repeat("x", 64)); !errors.Is(err, ErrInvalidNPSSOToken) {
		t.Fatalf("expected reconnection, got %v", err)
	}
	session, err := client.startSession(ctx, strings.Repeat("s", 64))
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ OK bool }
	err = client.withSession(ctx, &session, func(access string) error {
		return client.get(ctx, srv.URL+"/request", access, &result)
	})
	if err != nil || !result.OK || tokenRequests != 2 || session.Refresh != "refresh-fixture" {
		t.Fatalf("refresh failed, requests=%d success=%v error=%v", tokenRequests, result.OK, err)
	}
}

func TestPSNTrophiesExactVersionsAndHiddenFields(t *testing.T) {
	ctx := context.Background()
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		calls[path]++
		switch {
		case strings.HasSuffix(path, "/titles/trophyTitles"):
			if r.URL.Query().Get("npTitleIds") != "CUSA00000_00" {
				t.Error("lookup did not use an exact owned title ID")
			}
			if calls[path] == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			fmt.Fprint(w, `{"titles":[{"npTitleId":"CUSA00000_00","trophyTitles":[
				{"npCommunicationId":"NPWR00001_00","npServiceName":"trophy","trophyTitleName":"PS4 set","trophyTitlePlatform":"PS4","progress":17},
				{"npCommunicationId":"NPWR00002_00","npServiceName":"trophy2","trophyTitleName":"PS5 set","trophyTitlePlatform":"PS5","progress":0}
			]}]}`)
		case strings.Contains(path, "/users/me/"):
			fmt.Fprint(w, `{"trophySetVersion":"1","totalItemCount":3,"trophies":[
				{"trophyId":0,"earned":true,"earnedDateTime":"2026-10-01T10:00:00Z","trophyRare":0,"trophyEarnedRate":"12.5"},
				{"trophyId":1,"earned":false,"trophyHidden":true,"trophyEarnedRate":"10.0"},
				{"trophyId":2,"earned":true}
			]}`)
		case strings.HasSuffix(path, "/all/trophies"):
			fmt.Fprint(w, `{"trophySetVersion":"1","totalItemCount":3,"trophies":[
				{"trophyId":0,"trophyGroupId":"default","trophyType":"bronze","trophyName":"First"},
				{"trophyId":1,"trophyGroupId":"001","trophyHidden":true,"trophyType":"gold","trophyName":"Do not disclose","trophyDetail":"Secret","trophyIconUrl":"https://example.test/secret"},
				{"trophyId":2,"trophyGroupId":"001","trophyType":"silver","trophyName":"DLC trophy"}
			]}`)
		case strings.HasSuffix(path, "/trophyGroups"):
			fmt.Fprint(w, `{"trophyGroups":[{"trophyGroupId":"default","trophyGroupName":"Base"},{"trophyGroupId":"001","trophyGroupName":"Expansion"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		if strings.Contains(path, "NPWR00001") && r.URL.Query().Get("npServiceName") != "trophy" {
			t.Error("wrong PS4 trophy service")
		}
		if strings.Contains(path, "NPWR00002") && r.URL.Query().Get("npServiceName") != "trophy2" {
			t.Error("wrong PS5 trophy service")
		}
	}))
	defer srv.Close()
	client := NewClient()
	client.SetHTTPClient(srv.Client())
	client.SetGamelistURL(srv.URL)
	client.SetLimiter(rate.NewLimiter(rate.Inf, 1))
	tokens := session{Access: "test"}
	refs, err := client.lookupTrophySets(ctx, &tokens, []string{"CUSA00000_00"})
	if err != nil {
		t.Fatal(err)
	}
	for platform, wanted := range map[string]string{"playstation-4": "NPWR00001_00", "playstation-5": "NPWR00002_00"} {
		sets, err := client.trophySetsForGame(ctx, &tokens, platform, refs["CUSA00000_00"])
		if err != nil || len(sets) != 1 || sets[0].ID != wanted {
			t.Fatalf("wrong platform projection: %s %v", platform, err)
		}
		trophies := sets[0].Trophies
		if len(trophies) != 3 || len(sets[0].Groups) != 2 ||
			trophies[0].EarnedAt == nil || trophies[0].GlobalRate == nil || *trophies[0].GlobalRate != 12.5 ||
			!trophies[1].Hidden || trophies[1].Earned || trophies[1].Name != "" || trophies[1].Description != "" ||
			trophies[1].Icon != "" || trophies[1].GlobalRate != nil ||
			!trophies[2].Earned || trophies[2].EarnedAt != nil {
			t.Fatal("incorrect trophy normalization")
		}
	}
}

func TestParseDurationMeasuredZeroAndSeconds(t *testing.T) {
	for _, raw := range []string{"", "PT", "unknown", "PT9999999999999999999H"} {
		if parseDurationSeconds(raw) != nil {
			t.Errorf("expected absent measurement for %q", raw)
		}
	}
	for input, expected := range map[string]int64{"PT0S": 0, "PT1H2M3S": 3723} {
		got := parseDurationSeconds(input)
		if got == nil || *got != expected {
			t.Errorf("incorrect duration for %q", input)
		}
	}
}
