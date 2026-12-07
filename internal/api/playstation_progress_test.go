package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/services/playstationprogress"
)

func TestPlayStationTrophyAPIIsolationAndFilters(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	app := newTestEcho(t, testDB, testCfg())
	userID, token := setupUserGamesUser(t, testDB, app, "psn-progress")
	_, foreignToken := setupUserGamesUser(t, testDB, app, "psn-foreign")
	gameID := insertTestGame(t, testDB, "PlayStation fixture")
	insertTestUserGame(t, testDB, "ps-fixture", userID, int(gameID))
	ps4, ps5, storefront := "playstation-4", "playstation-5", "playstation-store"
	insertTestUserGamePlatform(t, testDB, "ps-fixture-4", "ps-fixture", &ps4, &storefront)
	insertTestUserGamePlatform(t, testDB, "ps-fixture-5", "ps-fixture", &ps5, &storefront)
	credentials := "encrypted-fixture"
	for _, entry := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO user_sync_configs(id,user_id,storefront,frequency,storefront_credentials) VALUES ('ps-config',?,'playstation-store','manual',?)`, []any{userID, credentials}},
		{`INSERT INTO external_games(id,user_id,storefront,external_id,title) VALUES ('ps-source',?,'playstation-store','CUSA00001_00','Fixture')`, []any{userID}},
		{`UPDATE user_game_platforms SET external_game_id='ps-source' WHERE id='ps-fixture-4'`, nil},
	} {
		if _, err := testDB.NewRaw(entry.sql, entry.args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	official := 28
	sets := []playstationprogress.Set{{
		ID: "NPWR00001_00", Name: "PS4 set", OfficialPercent: &official,
		Groups: []playstationprogress.Group{{ID: "default", Name: "Base"}, {ID: "001", Name: "Expansion"}},
		Trophies: []playstationprogress.Trophy{
			{ID: 0, Name: "Alpha", Category: "bronze", Group: "default", Earned: true},
			{ID: 1, Name: "Beta", Category: "silver", Group: "001", Description: "Complete a challenge"},
			{ID: 2, Name: "Spoiler", Description: "Secret ending", Hidden: true, Category: "gold", Group: "001"},
			{ID: 3, Name: "Delta", Category: "platinum", Group: "default", Earned: true, EarnedAt: &now},
		},
	}, {ID: "NPWR00009_00", Name: "Separate set",
		Groups:   []playstationprogress.Group{{ID: "default", Name: "Base"}},
		Trophies: []playstationprogress.Trophy{{ID: 0, Name: "Solo", Category: "bronze", Group: "default"}},
	}}
	if err := playstationprogress.Save(ctx, testDB, userID, "ps-config", "ps-source", ps4, &credentials,
		playstationprogress.Snapshot{Sets: sets, TrophiesAt: &now}); err != nil {
		t.Fatal(err)
	}
	const root = "/api/user-games/ps-fixture/platforms/"
	path := root + "ps-fixture-4/playstation-progress"
	type response struct {
		Available       bool
		Unlocked        int
		Total           int
		OfficialPercent *int `json:"official_percent"`
		FilteredTotal   int  `json:"filtered_total"`
		Items           []playstationprogress.Trophy
		Counts          []struct {
			Category        string
			Unlocked, Total int
		}
	}
	read := func(path string) response {
		t.Helper()
		rec := getAuth(t, app, path, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		var payload response
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}
	page := read(path + "?limit=1&offset=1&sort=category&group=001&status=locked")
	if page.FilteredTotal != 2 || len(page.Items) != 1 || page.Items[0].ID != 1 || page.Total != 4 ||
		page.Unlocked != 2 || page.OfficialPercent == nil || *page.OfficialPercent != 28 {
		t.Fatalf("global counts or filtered paging incorrect: %+v", page)
	}
	hidden := read(path + "?category=gold")
	if len(hidden.Items) != 1 || hidden.Items[0].Name != "Hidden trophy" || hidden.Items[0].Description != "" {
		t.Fatalf("hidden metadata exposed: %+v", hidden)
	}
	if page := read(path + "?q=Secret"); page.FilteredTotal != 0 {
		t.Fatal("search reveals hidden metadata")
	}
	if page := read(path + "?q=CHALLENGE&group=001"); page.FilteredTotal != 1 {
		t.Fatal("description search did not match a DLC trophy")
	}
	if page := read(path + "?set=NPWR00009_00"); page.Total != 1 || len(page.Counts) != 4 || page.Counts[3].Total != 0 {
		t.Fatal("sets merged or zero platinum misrepresented")
	}
	if page := read(root + "ps-fixture-5/playstation-progress"); page.Available {
		t.Fatal("PS5 association inherited PS4 data")
	}
	if response := getAuth(t, app, path, foreignToken); response.Code != http.StatusNotFound {
		t.Fatalf("foreign trophy access: %d", response.Code)
	}
	if _, err := testDB.NewRaw(`UPDATE user_sync_configs SET storefront_credentials='reconnected' WHERE id='ps-config'`).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if page := read(path); page.Available {
		t.Fatal("previous connection still visible")
	}
	if body := getAuth(t, app, path, token).Body.String(); strings.Contains(body, credentials) {
		t.Fatal("credential material in API response")
	}
}
