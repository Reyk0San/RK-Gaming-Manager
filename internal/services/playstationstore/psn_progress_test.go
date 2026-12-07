package playstationstore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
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
	err = client.withSession(ctx, &session, func(ctx context.Context, access string) error {
		return client.get(ctx, srv.URL+"/request", access, &result)
	})
	if err != nil || !result.OK || tokenRequests != 2 || session.Refresh != "refresh-fixture" {
		t.Fatalf("refresh failed, requests=%d success=%v error=%v", tokenRequests, result.OK, err)
	}
}

func TestPSNTrophiesExactVersionsAndHiddenFields(t *testing.T) {
	ctx := context.Background()
	calls := map[string]int{}
	var omitEarned atomic.Bool
	discovery, err := os.ReadFile("testdata/trophy-title-discovery.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		calls[path]++
		switch {
		case strings.HasPrefix(path, "/api/graphql"):
			fmt.Fprint(w, `{"data":{"purchasedTitlesRetrieve":{"games":[{"titleId":"CUSA00000_00","name":"Fixture","platform":"PS4"},{"titleId":"PPSA00000_00","name":"Fixture","platform":"PS5"}]}}}`)
		case strings.HasPrefix(path, "/api/gamelist"):
			fmt.Fprint(w, `{"titles":[],"totalItemCount":0}`)
		case strings.HasSuffix(path, "/titles/trophyTitles"):
			if r.URL.Query().Get("npTitleIds") != "CUSA00000_00,PPSA00000_00" {
				t.Error("lookup did not use an exact owned title ID")
			}
			if calls[path] == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write(discovery)
		case strings.Contains(path, "/users/me/"):
			earnings := `{"trophySetVersion":"1","totalItemCount":4,"trophies":[
				{"trophyId":0,"earned":true,"earnedDateTime":"2026-10-01T10:00:00Z","trophyRare":0,"trophyEarnedRate":"12.5"},
				{"trophyId":1,"earned":false,"trophyHidden":true,"trophyEarnedRate":"10.0"},
				{"trophyId":2,"earned":true},
                {"trophyId":3,"earned":false}
			]}`
			if omitEarned.Load() && strings.Contains(path, "NPWR00001") {
				earnings = strings.Replace(earnings, `"earned":true,"earnedDateTime":"2026-10-01T10:00:00Z",`, "", 1)
			}
			fmt.Fprint(w, earnings)
		case strings.HasSuffix(path, "/all/trophies"):
			fmt.Fprint(w, `{"trophySetVersion":"1","totalItemCount":4,"trophies":[
				{"trophyId":0,"trophyGroupId":"default","trophyType":"bronze","trophyName":"First"},
				{"trophyId":1,"trophyGroupId":"001","trophyHidden":true,"trophyType":"gold","trophyName":"Do not disclose","trophyDetail":"Secret","trophyIconUrl":"https://example.test/secret"},
				{"trophyId":2,"trophyGroupId":"001","trophyType":"silver","trophyName":"DLC trophy"},
                {"trophyId":3,"trophyGroupId":"default","trophyType":"platinum","trophyName":"Platinum"}
			]}`)
		case strings.HasSuffix(path, "/trophyGroups"):
			platform := "PS4"
			if strings.Contains(path, "NPWR00002") {
				platform = "PS5"
			}
			fmt.Fprintf(w, `{"trophyTitlePlatform":%q,"trophyGroups":[{"trophyGroupId":"default","trophyGroupName":"Base"},{"trophyGroupId":"001","trophyGroupName":"Expansion"}]}`, platform)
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
	client.SetGraphQLURL(srv.URL)
	client.SetAuthFn(func(context.Context, string) (string, error) { return "fixture-bearer-5782", nil })
	entries := map[string]ExternalGameEntry{}
	err = client.GetLibrary(ctx, "synthetic", 10, func(batch []ExternalGameEntry) error {
		for _, entry := range batch {
			entries[entry.ExternalID] = entry
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct {
		set             string
		count, progress int
	}{
		"CUSA00000_00": {"NPWR00001_00", 2, 17}, "PPSA00000_00": {"NPWR00002_00", 1, 0},
	} {
		snapshot := entries[id].Progress
		if snapshot == nil || snapshot.TrophiesAt == nil || len(snapshot.Sets) != want.count {
			t.Fatalf("missing library trophy observation for %s", id)
		}
		sets := snapshot.Sets
		if sets[0].ID != want.set || sets[0].OfficialPercent == nil || *sets[0].OfficialPercent != want.progress {
			t.Fatalf("wrong trophy mapping or progress for %s: %+v", id, sets[0])
		}
		trophies := sets[0].Trophies
		if len(trophies) != 4 || trophies[3].Category != "platinum" || trophies[3].Earned || len(sets[0].Groups) != 2 ||
			trophies[0].EarnedAt == nil || trophies[0].GlobalRate == nil || *trophies[0].GlobalRate != 12.5 ||
			!trophies[1].Hidden || trophies[1].Earned || trophies[1].Name != "" || trophies[1].Description != "" ||
			trophies[1].Icon != "" || trophies[1].GlobalRate != nil ||
			!trophies[2].Earned || trophies[2].EarnedAt != nil {
			t.Fatal("incorrect trophy normalization")
		}
	}

	// Follow a successful observation with a payload omitting a previously
	// earned trophy's status and date. The incoming set must never be published.
	omitEarned.Store(true)
	previous := entries["CUSA00000_00"].Progress.Sets[0]
	err = client.GetLibrary(ctx, "synthetic", 10, func(batch []ExternalGameEntry) error {
		for _, entry := range batch {
			entries[entry.ExternalID] = entry
		}
		return nil
	})
	var issues *SyncIssues
	if !errors.As(err, &issues) || !issues.Trophies {
		t.Fatalf("omitted earned state did not produce a partial result: %v", err)
	}
	sets := entries["CUSA00000_00"].Progress.Sets
	if len(sets) != 1 || sets[0].ID != "NPWR00003_00" || !previous.Trophies[0].Earned {
		t.Fatalf("invalid set should be withheld while the valid sibling is published: %+v", sets)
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

func TestPSNSecretsStayOffRedirectsAndResponses(t *testing.T) {
	const access = "opaque-access-fixture-831"
	const refresh = "opaque-refresh-fixture-928"
	npsso := strings.Repeat("S", 64)
	var redirected atomic.Int32
	thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer thirdParty.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize", "/token", "/redirect":
			w.Header().Set("Location", thirdParty.URL+"/third-party?ref="+access)
			w.WriteHeader(http.StatusTemporaryRedirect)
			fmt.Fprint(w, refresh)
		case "/echo":
			// A successful payload can also accidentally reflect an auth value.
			fmt.Fprintf(w, `{"profile":{"onlineId":"%s","npId":"account"}}`, r.URL.Query().Get("echo"))
		case "/failure":
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, npsso+access+refresh)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	client := NewClient()
	client.authURL, client.httpClient = srv.URL, srv.Client()
	client.limiter = rate.NewLimiter(rate.Inf, 1)
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("unsafe response was accepted")
		}
		for _, secret := range []string{npsso, access, refresh} {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("secret in error")
			}
		}
	}
	_, err := client.startSession(ctx, npsso)
	check(err)
	_, err = client.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	check(err)
	tokens := session{Access: access, Refresh: refresh, secrets: []string{npsso}}
	for _, path := range []string{"/redirect", "/failure", "/echo?echo=" + npsso, "/echo?echo=" + access, "/echo?echo=" + refresh} {
		var result any
		check(client.withSession(ctx, &tokens, func(ctx context.Context, bearer string) error {
			return client.get(ctx, srv.URL+path, bearer, &result)
		}))
		if result != nil {
			t.Fatal("unsafe response decoded")
		}
	}
	if redirected.Load() != 0 {
		t.Fatal("credential request followed a redirect")
	}
}

func TestPSNRejectsInconsistentTrophyPagination(t *testing.T) {
	for _, test := range []struct {
		name, page string
	}{
		{"missing count", `{"trophySetVersion":"1","trophies":[]}`},
		{"truncated result", `{"trophySetVersion":"1","totalItemCount":2,"trophies":[{"trophyId":0}]}`},
		{"skipped offset", `{"trophySetVersion":"1","totalItemCount":2,"nextOffset":2,"trophies":[{"trophyId":0}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, test.page)
			}))
			defer srv.Close()
			c := NewClient()
			c.SetGamelistURL(srv.URL)
			c.SetLimiter(rate.NewLimiter(rate.Inf, 1))
			if items, _, err := collectTrophyPages[psnTrophyDefinition](context.Background(), c,
				&session{Access: "opaque-token-fixture"}, "/trophies", "trophy2"); err == nil || items != nil {
				t.Fatal("inconsistent page accepted as a replacement")
			}
		})
	}
}

func TestPSNConceptHandoffIsScopedAndRefreshes(t *testing.T) {
	var authorizations, refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			authorizations.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		case "/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("refresh_token") != "fixture-refresh" {
				t.Error("unexpected refresh grant")
			}
			if refreshes.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			fmt.Fprint(w, `{"access_token":"fixture-new-bearer"}`)
		default:
			switch r.Header.Get("Authorization") {
			case "Bearer fixture-old-bearer":
				w.WriteHeader(http.StatusUnauthorized)
			case "Bearer fixture-new-bearer":
				fmt.Fprint(w, `[{"id":123}]`)
			default:
				t.Error("unexpected concept authorization")
				w.WriteHeader(http.StatusForbidden)
			}
		}
	}))
	defer server.Close()
	client := NewClient()
	client.authURL, client.gamelistURL, client.httpClient = server.URL, server.URL, server.Client()
	client.SetLimiter(rate.NewLimiter(rate.Inf, 1))
	ctx := context.Background()
	npsso := strings.Repeat("z", 64)
	scoped := client.ForConnection("alice", "fixture-ciphertext-1")
	scoped.offerConceptSession(session{Access: "fixture-old-bearer", Refresh: "fixture-refresh"})
	for _, other := range []*Client{
		client.ForConnection("bob", "fixture-ciphertext-1"),
		client.ForConnection("alice", "fixture-ciphertext-2"),
	} {
		if _, err := other.ConceptSession(ctx, npsso); !errors.Is(err, ErrInvalidNPSSOToken) {
			t.Fatalf("unrelated connection used the cached session: %v", err)
		}
	}
	resolve, err := client.ForConnection("alice", "fixture-ciphertext-1").ConceptSession(ctx, npsso)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"CUSA00000_00", "PPSA00000_00"} {
		if link, err := resolve(ctx, id); err != nil || link != "123" {
			t.Fatalf("resolve after refresh: %q, %v", link, err)
		}
	}
	if _, err := scoped.ConceptSession(ctx, npsso); !errors.Is(err, ErrInvalidNPSSOToken) {
		t.Fatalf("handoff should only be consumed once: %v", err)
	}
	if authorizations.Load() != 3 || refreshes.Load() != 2 {
		t.Fatalf("unexpected OAuth requests: authorization=%d refresh=%d", authorizations.Load(), refreshes.Load())
	}
}

func TestPSNPartialLibraryReportsEnrichmentIssues(t *testing.T) {
	for _, tc := range []struct {
		name                                      string
		playtimeStatus, trophyStatus              int
		wantPlaytime, wantTrophies, wantRateLimit bool
		discovery                                 string
	}{
		{"playtime", 503, 200, true, false, false, ""},
		{"trophy", 200, 503, false, true, false, ""},
		{"rate-limited", 200, 429, false, true, true, ""},
		{"omitted-title", 200, 200, false, true, false, `{"titles":[]}`},
		{"explicit-empty-set", 200, 200, false, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasPrefix(r.URL.Path, "/api/graphql"):
					fmt.Fprint(w, `{"data":{"purchasedTitlesRetrieve":{"games":[{"titleId":"PPSA00000_00","name":"Fixture","platform":"PS5"}]}}}`)
				case strings.HasPrefix(r.URL.Path, "/api/gamelist"):
					w.WriteHeader(tc.playtimeStatus)
					fmt.Fprint(w, `{"titles":[],"totalItemCount":0}`)
				case strings.HasSuffix(r.URL.Path, "/titles/trophyTitles"):
					w.Header().Set("Retry-After", "120")
					w.WriteHeader(tc.trophyStatus)
					if tc.discovery != "" {
						fmt.Fprint(w, tc.discovery)
					} else {
						fmt.Fprint(w, `{"titles":[{"npTitleId":"PPSA00000_00","trophyTitles":[]}]}`)
					}
				default:
					t.Error("unexpected request")
				}
			}))
			defer server.Close()
			client := NewClient()
			client.SetHTTPClient(server.Client())
			client.SetGamelistURL(server.URL)
			client.SetGraphQLURL(server.URL)
			client.SetLimiter(rate.NewLimiter(rate.Inf, 1))
			client.SetAuthFn(func(context.Context, string) (string, error) { return "fixture-token", nil })
			var published []ExternalGameEntry
			err := client.GetLibrary(context.Background(), "unused", 10, func(batch []ExternalGameEntry) error {
				published = append(published, batch...)
				return nil
			})
			var issues *SyncIssues
			switch {
			case !tc.wantPlaytime && !tc.wantTrophies:
				if err != nil {
					t.Fatalf("explicit empty mapping was not a success: %v", err)
				}
			case !errors.As(err, &issues) || issues.Playtime != tc.wantPlaytime || issues.Trophies != tc.wantTrophies || issues.RateLimited != tc.wantRateLimit:
				t.Fatalf("unexpected sync outcome: %v", err)
			}
			if len(published) != 1 || published[0].Progress.TrophiesAt != nil {
				t.Fatal("partial sync lost ownership or published fabricated trophies")
			}
		})
	}
}

func TestPSNTrophyLookupRecoversOtherTitlesAfterBatchRejection(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Query().Get("npTitleIds") {
		case "CUSA00000_00,PPSA00000_00", "PPSA00000_00":
			w.WriteHeader(http.StatusNotFound)
		case "CUSA00000_00":
			fmt.Fprint(w, `{"titles":[{"npTitleId":"CUSA00000_00","trophyTitles":[{"npCommunicationId":"NPWR00001_00","npServiceName":"trophy"}]}]}`)
		default:
			t.Error("discovery used an unexpected title")
		}
	}))
	defer server.Close()
	client := NewClient()
	client.SetHTTPClient(server.Client())
	client.SetGamelistURL(server.URL)
	client.SetLimiter(rate.NewLimiter(rate.Inf, 1))
	refs, err := client.lookupTrophySets(context.Background(), &session{Access: "fixture"}, []string{"CUSA00000_00", "PPSA00000_00"})
	if !errors.Is(err, responseStatus(http.StatusNotFound)) || requests.Load() != 3 || len(refs["CUSA00000_00"]) != 1 || len(refs["PPSA00000_00"]) != 0 {
		t.Fatalf("valid exact mapping lost after rejected batch: refs=%+v requests=%d error=%v", refs, requests.Load(), err)
	}
}

func TestPSNPartialDiscoveryKeepsExplicitMappings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"titles":[{"npTitleId":"CUSA00000_00","trophyTitles":[]}]}`)
	}))
	defer server.Close()
	client := NewClient()
	client.SetHTTPClient(server.Client())
	client.SetGamelistURL(server.URL)
	client.SetLimiter(rate.NewLimiter(rate.Inf, 1))
	mappings, err := client.lookupTrophySets(context.Background(), &session{Access: "fixture-token"}, []string{"CUSA00000_00", "PPSA00000_00"})
	if _, found := mappings["CUSA00000_00"]; !found || len(mappings) != 1 || err == nil {
		t.Fatalf("expected a retained explicit mapping and a coverage error: %v, %v", mappings, err)
	}
}
