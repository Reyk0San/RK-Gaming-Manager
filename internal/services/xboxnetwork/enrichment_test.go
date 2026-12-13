package xboxnetwork

import (
	"encoding/json"
	"reflect"
	"strings"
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

func TestMediaRejectionReasonsAndRedaction(t *testing.T) {
	const domain = "https://images-eds-ssl.xboxlive.com"
	for _, test := range []struct{ url, reason string }{
		{domain + "/achievement?width=32", "query_key"},
		{domain + "/achievement?w=0", "query_value"},
		{domain + "/achievement?w=32&w=64", "query_duplicate"},
		{domain + "/achievement?w=%FF&h=%", "invalid_query"},
		{domain + "/../achievement", "invalid_path"},
		{domain + "/asset%2fother", "invalid_path"},
		{domain + "/asset#secret", "fragment"},
		{"https://user:secret@images-eds-ssl.xboxlive.com/asset", "userinfo"},
		{"https://images-eds-ssl.xboxlive.com:443/asset", "port"},
		{"https://images-eds-ssl.xboxlive.com.evil.example/asset", "domain"},
		{"https://127.0.0.1/asset", "domain"},
		{"https://[::1]/asset", "port"},
		{"http://images-eds-ssl.xboxlive.com/asset", "non_https"},
		{"/asset", "relative_url"},
		{domain + "/" + strings.Repeat("x", 2048), "url_too_long"},
		{domain + "/achievement?w=256", ""},
	} {
		got, reason := inspectAchievementURL(test.url, nil)
		if reason != test.reason || (got != "") != (reason == "") {
			t.Errorf("%q => %q %q, want %q", test.url, got, reason, test.reason)
		}
	}
	counts := map[string]int{}
	raw := json.RawMessage(`[{"type":"special-secret-type","url":"https://credential.example/secret-path?secret-key=secret-value&width=20"},{"type":"Icon","url":"https://images-eds-ssl.xboxlive.com/asset"}]`)
	got := inspectAchievementMedia(raw, true, counts)
	encoded, err := json.Marshal(counts)
	if got.Status != "withheld" || got.URL != "" || err != nil || strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "credential") ||
		counts["media_key_width"] != 1 || counts["media_type_other"] != 1 || counts["media_asset_withheld"] != 1 {
		t.Fatalf("unexpected report %v %s", got, encoded)
	}
}

func TestStoreReferenceProductEvidence(t *testing.T) {
	const productID = "9NNX1VVR3KNQ"
	ref := "https://www.xbox.com/fr-FR/games/store/forza-horizon-5/" + productID
	for _, test := range []struct {
		links      []string
		id, status string
	}{
		{[]string{ref, "https://apps.microsoft.com/detail/" + productID}, productID, "external_reference"},
		{[]string{ref, "https://www.xbox.com/en-US/games/store/sample/9ABCDEF12345"}, "", "ambiguous_store_candidates"},
		{[]string{"https://evil.example/redirect/" + productID, ref + "?url=http://127.0.0.1"}, "", "missing_product_id"},
	} {
		id, status := referenceProduct(test.links)
		if id != test.id || status != test.status {
			t.Fatalf("%v: %s %s", test.links, id, status)
		}
	}
	// The field names mirror a public FR catalogue response. The shape here
	// is reduced to the evidence used by the verifier.
	const raw = `{"ProductId":"9NNX1VVR3KNQ","ProductKind":"Game","ProductType":"Game",
	"AlternateIds":[{"IdType":"XboxTitleId","Value":"2030093255"}],
	"LocalizedProperties":[{"ProductTitle":"Forza Horizon 5","Markets":["FR"]}],
	"MarketProperties":[{"OriginalReleaseDate":"2021-11-09T00:00:00.0000000Z","Markets":["FR"]}],
	"Properties":{"IsDemo":false,"XboxConsoleGenCompatible":["ConsoleGen8","ConsoleGen9"]},
	"DisplaySkuAvailabilities":[{"Sku":{"Properties":{"IsBundle":false,"IsTrial":false}},"Availabilities":[{"Markets":["FR"],"Conditions":{"ClientConditions":{"AllowedPlatforms":[{"PlatformName":"Windows.Xbox"},{"PlatformName":"Windows.Desktop"}]}}}]}]}`
	for _, test := range []struct{ change, replacement, status string }{
		{"", "", "verified_fr"},
		{"2030093255", "99999", "catalog_identity_conflict"},
		{"XboxTitleId", "OtherIdentity", "catalog_xbox_title_id_missing"},
		{"Forza Horizon 5", "Forza Horizon 5 Deluxe", "catalog_edition_conflict"},
		{"2021-11-09", "2020-11-09", "catalog_edition_conflict"},
		{`"IsTrial":false`, `"IsTrial":true`, "catalog_edition_conflict"},
		{"Windows.Desktop", "Windows.Mobile", "catalog_platform_conflict"},
	} {
		var product catalogProduct
		data := strings.Replace(raw, test.change, test.replacement, 1)
		if err := json.Unmarshal([]byte(data), &product); err != nil {
			t.Fatal(err)
		}
		status := product.validateReference(storeEvidence{TitleID: "2030093255", Name: "Forza Horizon 5", Category: "game", Year: "2021", Platforms: []string{"xbox-one", "xbox-series", "pc-windows"}})
		if status != test.status {
			t.Errorf("%+v => %s", test, status)
		}
	}
}

func TestUnknownOriIsReviewOnly(t *testing.T) {
	name := "Ori and the Blind Forest: Definitive Edition"
	level, candidates := rankMatches(name, "unknown", "2016", []string{"xbox-one"}, []candidate{
		{ID: 1, Name: "Ori and the Blind Forest", Year: "2015", Platforms: []int{49}},
		{ID: 2, Name: name, Year: "2016", Platforms: []int{49}},
		{ID: 3, Name: name, Year: "2016", Platforms: []int{6}},
	}, 2)
	if level != "probable" || len(candidates) != 1 || candidates[0].ID != 2 {
		t.Fatal(level, candidates)
	}
}

func TestXboxOpaqueMediaWrapper(t *testing.T) {
	const prefix = "https://images-eds-ssl.xboxlive.com/image?url="
	const key = "abcdefgh_0123456789ABC.Abcde0123456789abcdefgh_0123456789ABCDEFGH.Abcde012345678"
	for _, tc := range []struct{ input, reason string }{
		{prefix + key, ""},
		{prefix + key + "&format=png&w=128", ""},
		{prefix + key + "&url=" + key, "query_duplicate"},
		{prefix + key + "&format=webp", "query_value"},
		{prefix + "https%3A%2F%2Fexample.com%2Fimage%3Fx%3Dsecret", "wrapper_nested_destination"},
		{prefix + "http://127.0.0.1/image", "wrapper_nested_destination"},
		{prefix + "%2F%2F169.254.169.254", "wrapper_nested_destination"},
		{prefix + "https%253A%252F%252Fexample.com", "wrapper_encoding"},
		{prefix + "abcdefgh%5F0123456789ABC" + key[22:], "wrapper_encoding"},
		{prefix + "localhost", "wrapper_key_shape"},
		{prefix + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "wrapper_key_shape"},
		{prefix + "eyJ" + key, "wrapper_key_shape"},
		{strings.Replace(prefix, "/image?", "/other?", 1) + key, "wrapper_origin_path"},
		{strings.Replace(prefix, "images-eds-ssl", "images-eds", 1) + key, "wrapper_origin_path"},
	} {
		got, reason := inspectAchievementURL(tc.input, nil)
		if reason != tc.reason || (got != "") != (reason == "") {
			t.Errorf("reason %q, want %q", reason, tc.reason)
		}
	}
	counts := map[string]int{}
	_, _ = inspectAchievementURL(prefix+"https%3A%2F%2Fuser%3Asecret%40private.example%2Fimage%3Ftoken%3Dsecret", counts)
	encoded, err := json.Marshal(counts)
	if err != nil || strings.Contains(string(encoded), "private.example") || strings.Contains(string(encoded), "secret") ||
		counts["media_nested_type_url"] != 1 || counts["media_nested_scheme_https"] != 1 ||
		counts["media_nested_encoding_escaped"] != 1 || counts["media_nested_query_present"] != 1 {
		t.Fatalf("unexpected anonymous diagnostics: %s (%v)", encoded, err)
	}
}

func TestCatalogueIdentityFormats(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{}`, "catalog_alternate_ids_missing"},
		{`{"AlternateIds":[{"IdType":"LegacyWindowsStoreProductId","Value":"42"}]}`, "catalog_xbox_title_id_missing"},
		{`{"AlternateIds":[{"IdType":"XboxTitleId","Value":42}]}`, ""},
		{`{"AlternateIds":[{"IdType":"XboxTitleId","Value":"42"}]}`, ""},
		{`{"AlternateIds":[{"IdType":"XboxTitleId","Value":null}]}`, "catalog_xbox_title_id_malformed"},
		{`{"AlternateIds":[{"IdType":"XboxTitleId","Value":"43"}]}`, "catalog_identity_conflict"},
	} {
		var p catalogProduct
		if err := json.Unmarshal([]byte(tc.input), &p); err != nil {
			t.Fatal(err)
		}
		if got := p.identityDiagnostic("42"); got != tc.want {
			t.Errorf("%s => %q, want %q", tc.input, got, tc.want)
		}
	}
}
