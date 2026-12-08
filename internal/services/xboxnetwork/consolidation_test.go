package xboxnetwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestTitleMatching(t *testing.T) {
	hits := []candidate{{ID: 1, Name: "Sample", Platforms: []int{49, 169, 6}}, {ID: 2, Name: "Sample Deluxe", Platforms: []int{169}}, {ID: 3, Name: "Sample Definitive", Platforms: []int{49}}, {ID: 4, Name: "Sample Remastered", Platforms: []int{6}}, {ID: 5, Name: "Sample Remake", Platforms: []int{169}}, {ID: 6, Name: "Sample Demo", Platforms: []int{49}}, {ID: 7, Name: "Sample Game Preview", Platforms: []int{6}}}
	for _, tc := range []struct {
		name, kind, platform string
		confirmed            int
		level                string
	}{
		{"Sample", "Game", "xbox-one", 0, "probable"}, {"Sample", "Game", "pc-windows", 1, "certain"},
		{"Sample Deluxe", "Game", "xbox-one", 0, "none"}, {"Sample Deluxe", "Game", "xbox-series", 0, "probable"},
		{"Sample Definitive", "Game", "xbox-one", 0, "probable"}, {"Sample remastered", "Game", "pc-windows", 0, "probable"},
		{"Sample Remake", "Game", "xbox-series", 0, "probable"}, {"Sample Demo", "Game", "xbox-one", 0, "probable"},
		{"Sample Game Preview", "Game", "pc-windows", 0, "probable"}, {"Sample", "Application", "pc-windows", 1, "none"},
		{"Sample", "", "xbox-one", 1, "probable"}, {"Sample", "Game", "unrecognized", 0, "none"},
	} {
		got, _ := rankMatches(tc.name, titleCategory(tc.kind, "", tc.name), "", []string{tc.platform}, hits, tc.confirmed)
		if got != tc.level {
			t.Errorf("%+v got %s", tc, got)
		}
	}
	dated := []candidate{{ID: 1, Name: "Sample", Year: "2022", Platforms: []int{49}}}
	for _, year := range []string{"", "2020", "2022"} {
		level, _ := rankMatches("Sample", "game", year, []string{"xbox-one"}, dated, 0)
		if (level == "certain") != (year == "2022") {
			t.Fatal(year, level)
		}
	}
	both := append(hits, candidate{ID: 8, Name: "Sample", Platforms: []int{169}})
	got, candidates := rankMatches("Sample", "game", "", []string{"pc-windows", "xbox-series"}, both, 1)
	if got != "ambiguous" || len(candidates) != 2 {
		t.Fatal(got, candidates)
	}
	for k, want := range map[string]string{"Sample Demo": "demo", "Sample Game Preview": "game_preview"} {
		if cat := titleCategory("Game", "", k); cat != want {
			t.Fatal(cat)
		}
	}
}

func TestAchievementMedia(t *testing.T) {
	for _, tc := range []struct {
		state, asset string
		visible      bool
	}{
		{"NotStarted", "https://images-eds-ssl.xboxlive.com/path", false}, {"Achieved", "https://images-eds-ssl.xboxlive.com/path", true},
		{"Achieved", "https://images-eds-ssl.xboxlive.com.evil.example/a", false}, {"Achieved", "https://images-eds-ssl.xboxlive.com/a?token=x", false},
		{"Achieved", "https://someone@images-eds-ssl.xboxlive.com/a", false}, {"Achieved", "http://images-eds-ssl.xboxlive.com/a", false},
	} {
		raw := fmt.Sprintf(`{"id":"a","serviceConfigId":"11111111-1111-4111-8111-111111111111","titleAssociations":[{"id":1}],"isSecret":true,"progressState":%q,"name":"SPOILER","lockedDescription":"SPOILER","mediaAssets":[{"type":"Icon","url":%q}],"rarity":{"currentCategory":"Rare","currentPercentage":9.5},"rewards":[]}`, tc.state, tc.asset)
		item, ok := achievement(json.RawMessage(raw), "1")
		if !ok || (item.ImageURL != "") != tc.visible || item.RarityCategory != "rare" || item.Rarity == nil || tc.state == "NotStarted" && (item.Name == "SPOILER" || item.Description != "") {
			t.Fatal(tc, item)
		}
	}
}
func TestMinutesValueTypes(t *testing.T) {
	for literal, want := range map[string]string{"0": "observed_zero", "20": "observed", "null": "unavailable", "{}": "invalid_format", "1.5": "invalid_conversion", "-2": "invalid_negative", "9223372036854775808": "invalid_range"} {
		raw := fmt.Sprintf(`{"statlistscollection":[{"stats":[{"xuid":"1","scid":"a","name":"MinutesPlayed","value":%s}]}]}`, literal)
		_, got := parseMinutes(json.RawMessage(raw), "1", "a")
		if got != want {
			t.Fatal(literal, got)
		}
	}
}

func TestRecentProfileReducesRequests(t *testing.T) {
	// Both paths exchange tokens and validate the same signed XSTS account claims.
	for _, fresh := range []bool{false, true} {
		calls := 0
		client := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			calls++
			var body string
			switch req.URL.Host {
			case "user.auth.xboxlive.com":
				body = `{"Token":"test"}`
			case "xsts.auth.xboxlive.com":
				body = `{"Token":"test","DisplayClaims":{"xui":[{"uhs":"100","xid":"42"}]}}`
			case "profile.xboxlive.com":
				body = `{"profileUsers":[{"id":"42"}]}`
			default:
				t.Fatalf("unexpected host %s", req.URL.Host)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		var id sessionIdentity
		err := readSessionIdentity(context.Background(), client, "fixture", nil, &id, fresh)
		want := 3
		if fresh {
			want = 2
		}
		if err != nil || calls != want || id.xuid != "42" {
			t.Fatal(calls, err)
		}
	}
}
