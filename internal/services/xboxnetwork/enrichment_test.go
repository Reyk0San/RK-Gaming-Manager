package xboxnetwork

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAchievementMetadataDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		payload string
		hidden  bool
		want    string
	}{
		{`null`, false, "absent"},
		{`[]`, false, "absent"},
		{`{}`, false, "unrecognized"},
		{`[{"type":"Background","url":"https://dlassets-ssl.xboxlive.com/art"}]`, false, "unrecognized"},
		{`[{"type":"Icon","url":"https://dlassets-ssl.xboxlive.com/art?w=256"}]`, false, "accepted"},
		{`[{"type":"icon","url":"https://images-eds-ssl.xboxlive.com/art?h=128"}]`, true, "withheld"},
		{`[{"type":"Icon","url":"https://images-eds-ssl.xboxlive.com/image?url=https://other.example/"}]`, false, "rejected"},
		{`[{"type":"Icon","url":"https://images-eds-ssl.xboxlive.com:443/art"}]`, false, "rejected"},
	} {
		url, got := achievementMedia(json.RawMessage(tc.payload), tc.hidden)
		if got != tc.want || (url != "") != (got == "accepted") {
			t.Errorf("%+v => %s, %q", tc, got, url)
		}
	}
	for _, tc := range []struct {
		payload, status string
		present         bool
	}{
		{`null`, "absent", false}, {`{"currentPercentage":null}`, "unrecognized", false},
		{`{"currentCategory":"Rare"}`, "category_only", false},
		{`{"currentPercentage":0}`, "measured", true}, {`{"currentPercentage":3.9}`, "measured", true},
		{`{"currentPercentage":"0"}`, "unrecognized", false},
	} {
		value, _, got := achievementRarity(json.RawMessage(tc.payload))
		if got != tc.status || (value != nil) != tc.present {
			t.Errorf("%+v => %v, %s", tc, value, got)
		}
	}
}
func TestDeclaredPlatformContradictions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		raw, want []string
		conflict  bool
	}{
		{"Battlefield 6", []string{"Scarlett", "XboxSeries"}, []string{"xbox-series"}, false},
		{"Battlefield 6", []string{"Win32"}, []string{"pc-windows"}, false},
		{"Dead Cells", []string{"Durango", "XboxOne", "Windows"}, []string{"xbox-one", "pc-windows"}, false},
		{"Ori and the Blind Forest: Definitive Edition", []string{"Durango"}, []string{"xbox-one"}, false},
		{"Ori and the Blind Forest: Definitive Edition - Nintendo Switch", []string{"Durango"}, []string{"xbox-one"}, true},
		{"Gears of War: Ultimate Edition for Windows 10", []string{"Durango", "Win32"}, []string{"xbox-one", "pc-windows"}, true},
	} {
		platforms, conflict := titlePlatforms(tc.name, tc.raw)
		if !reflect.DeepEqual(platforms, tc.want) || conflict != tc.conflict {
			t.Errorf("%+v => %v %t", tc, platforms, conflict)
		}
	}
	if titleCategory("Game", "", "Dolphin") != "game" || titleCategory("Game", "Application", "Dolphin") != "application" || titleCategory("", "", "Ori and the Blind Forest: Definitive Edition") != "unknown" {
		t.Fatal("classification should require explicit evidence")
	}
}
func TestGroundedPlatformRanking(t *testing.T) {
	hits := []candidate{{ID: 399496, Name: "Grounded", Platforms: []int{6}}, {ID: 125624, Name: "Grounded", Platforms: []int{6, 49, 169}}}
	level, ranked := rankMatches("Grounded", "game", "", []string{"xbox-one", "xbox-series", "pc-windows"}, hits, 0)
	if level != "ambiguous" || len(ranked) != 2 || ranked[0].ID != 125624 || ranked[0].PlatformCoverage != 3 || ranked[1].PlatformCoverage != 1 {
		t.Fatal(level, ranked)
	}
}
func TestExplicitProductEvidence(t *testing.T) {
	const id = "9ABCDEF12345"
	for _, tc := range []struct {
		direct   string
		nested   []string
		want     string
		conflict bool
	}{
		{"", []string{"12345", id}, id, false},
		{"9abcdef12345", []string{id}, id, false},
		{id, []string{"9ZZZZZZ00000"}, "", true},
		{"12345", nil, "", false},
	} {
		got, conflict := explicitProduct(tc.direct, tc.nested)
		if got != tc.want || conflict != tc.conflict {
			t.Fatal(tc, got, conflict)
		}
	}
}
