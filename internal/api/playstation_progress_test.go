package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/drzero42/nexorious/internal/services/playstationprogress"
	"github.com/uptrace/bun"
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
	// A later partial response can explicitly hide one set without deleting
	// any sets it did not include.
	later := now.Add(time.Hour)
	if err := playstationprogress.Save(ctx, testDB, userID, "ps-config", "ps-source", ps4, &credentials,
		playstationprogress.Snapshot{Sets: []playstationprogress.Set{{ID: sets[1].ID, Hidden: true}}, TrophiesAt: &later}); err != nil {
		t.Fatal(err)
	}
	if page := read(path); page.Total != 4 || page.Unlocked != 2 {
		t.Fatal("partial trophy response removed an omitted set")
	}
	if _, err := testDB.NewRaw(`INSERT INTO progress_observations(user_game_platform_id,hours_played,source_account_id)
		VALUES ('ps-fixture-4',12,encode(sha256(convert_to(?, 'UTF8')), 'hex'))`, credentials).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := testDB.NewRaw(`UPDATE user_game_platforms SET hours_played=12 WHERE id='ps-fixture-4'`).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if response := deleteAuth(t, app, "/api/sync/playstation-store/connection", token); response.Code != http.StatusNoContent {
		t.Fatalf("disconnect failed: %d %s", response.Code, response.Body.String())
	}
	if page := read(path); page.Available {
		t.Fatal("disconnected snapshot remained visible")
	}
	var gameHours struct {
		Hours     float64 `json:"hours_played"`
		Platforms []struct {
			Hours    *float64 `json:"hours_played"`
			Playtime struct {
				Observed *float64 `json:"observed_hours"`
			}
		}
	}
	gameResponse := getAuth(t, app, "/api/user-games/ps-fixture", token)
	if err := json.Unmarshal(gameResponse.Body.Bytes(), &gameHours); err != nil || gameResponse.Code != http.StatusOK ||
		gameHours.Hours != 0 || len(gameHours.Platforms) != 2 {
		t.Fatalf("old connection affected game projection: %d (%v)", gameResponse.Code, err)
	}
	for _, platform := range gameHours.Platforms {
		if platform.Hours != nil || platform.Playtime.Observed != nil {
			t.Fatal("old connection playtime exposed on a platform")
		}
	}
	var historical float64
	if err := testDB.NewRaw(`SELECT hours_played FROM progress_observations WHERE user_game_platform_id='ps-fixture-4'`).Scan(ctx, &historical); err != nil || historical != 12 {
		t.Fatal("disconnect removed the historical observation")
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

func TestPlayStationMigrationPreservesSteamAndManualOverrides(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	app := newTestEcho(t, testDB, testCfg())
	userID, token := setupUserGamesUser(t, testDB, app, "psn-migration")
	gameID := insertTestGame(t, testDB, "Existing Steam game")
	insertTestUserGame(t, testDB, "existing-steam", userID, int(gameID))
	pc, steam := "pc-windows", "steam"
	insertTestUserGamePlatform(t, testDB, "existing-steam-platform", "existing-steam", &pc, &steam)
	rec := putJSONAuth(t, app, "/api/user-games/existing-steam/platforms/existing-steam-platform", map[string]any{"hours_played": 0.0, "achievements_unlocked": 2}, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("seed manual override: %d %s", rec.Code, rec.Body.String())
	}
	for _, query := range []string{
		`INSERT INTO external_games(id,user_id,storefront,external_id,title) VALUES ('existing-steam-ext',?,'steam','123','Existing Steam game')`,
		`INSERT INTO steam_progress_snapshots(external_game_id,account_id,credential_tag,observed_at,hours_played,achievements,achievements_observed_at)
			SELECT id,'account-a','tag-a',now(),99,'[{"id":"preserved"}]',now() FROM external_games WHERE user_id=? AND id='existing-steam-ext'`,
		`INSERT INTO progress_observations(user_game_platform_id,hours_played,achievements_unlocked,source_account_id)
			SELECT p.id,99,4,'account-a' FROM user_game_platforms p JOIN user_games g ON g.id=p.user_game_id
			WHERE g.user_id=? AND p.id='existing-steam-platform'`,
	} {
		if _, err := testDB.NewRaw(query, userID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	readMigration := func(direction string) string {
		t.Helper()
		raw, err := migrations.FS.ReadFile("20261029000003_playstation_progress." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	up, down := readMigration("up"), readMigration("down")
	rollback := errors.New("roll back migration fixture")
	err := testDB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		preserved := func() string {
			t.Helper()
			var snapshot string
			if err := tx.NewRaw(`SELECT jsonb_build_array(to_jsonb(p),to_jsonb(m),to_jsonb(o),to_jsonb(s))::text
				FROM user_game_platforms p
				JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id
				JOIN progress_observations o ON o.user_game_platform_id=p.id
				CROSS JOIN steam_progress_snapshots s
				WHERE p.id='existing-steam-platform' AND s.external_game_id='existing-steam-ext'`).Scan(ctx, &snapshot); err != nil {
				t.Fatal(err)
			}
			return snapshot
		}
		before := preserved()
		for _, step := range []struct {
			sql       string
			wantTable bool
		}{{down, false}, {up, true}, {down, false}} {
			if _, err := tx.ExecContext(ctx, step.sql); err != nil {
				return err
			}
			var exists bool
			if err := tx.NewRaw(`SELECT to_regclass('playstation_progress_snapshots') IS NOT NULL`).Scan(ctx, &exists); err != nil {
				return err
			}
			if exists != step.wantTable || preserved() != before {
				t.Fatal("migration changed existing Steam data or manual overrides")
			}
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("migration round trip: %v", err)
	}
}
