package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/google/uuid"
)

func TestXboxDiscoveryLegacyPlatformStorage(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	app := newTestEcho(t, testDB, testCfg())
	user, token := setupUserGamesUser(t, testDB, app, "xbox-csv-owner")
	other, otherToken := setupUserGamesUser(t, testDB, app, "xbox-csv-other")
	historical, _ := setupUserGamesUser(t, testDB, app, "xbox-csv-historical")
	epoch := uuid.NewString()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(query, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	exec(`INSERT INTO games(id,title,igdb_platform_ids) VALUES
		(116200,'Back 4 Blood','169,48,6,167,49'),
		(125624,'Grounded','[169,48,6,167,49]'),
		(501,'Malformed','[49,2147483648]'),(502,'Missing',NULL)`)
	for _, fixture := range []struct{ user, epoch, entry, platform, external string }{
		{user, epoch, "legacy-owner", "legacy-xbox", "legacy-external"},
		{other, uuid.NewString(), "legacy-other", "other-xbox", "other-external"},
		{historical, uuid.NewString(), "legacy-historical", "historical-xbox", "historical-external"},
	} {
		account := uuid.NewString()
		exec(`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42')`, account, fixture.user)
		exec(`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile)
			VALUES(?,?,?,1,'fixture-only','{}')`, fixture.user, account, fixture.epoch)
		exec(`INSERT INTO user_games(id,user_id,game_id,play_status,personal_notes,personal_rating)
			VALUES(?,?,116200,'in_progress','personal notes',8)`, fixture.entry, fixture.user)
		var resolvedID *int
		if fixture.user == historical {
			id := 116200
			resolvedID = &id
		}
		exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id)
			VALUES(?,?,'microsoft-store','210179407','Back 4 Blood',?)`, fixture.external, fixture.user, resolvedID)
		exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,ownership_status,hours_played)
			VALUES(?,?,'xbox-one','microsoft-store','owned',0)`, fixture.platform, fixture.entry)
		exec(`INSERT INTO progress_manual_overrides(user_game_platform_id,hours_played) VALUES(?,0)`, fixture.platform)
		exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,category,platforms,match_level,match_key,candidates,
			seconds,earned,possible,score,max_score,playtime_at,achievements_at)
			VALUES(?,'210179407',?,'game',ARRAY['xbox-one'],'probable',jsonb_build_array('Back 4 Blood','game',ARRAY['xbox-one'],false,NULL,NULL)::text,
			'[{"id":116200,"name":"Back 4 Blood","platform_ids":[169,48,6,167,49],"cover_art_url":"https://images.igdb.com/fixture.jpg"}]',
			67020,15,93,220,1380,now(),now())`, account, fixture.external)
	}
	exec(`UPDATE user_game_platforms SET external_game_id='historical-external',sync_from_source=true WHERE id='historical-xbox'`)
	exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title) VALUES
		('keep-steam',?,'steam','11','Steam'),('keep-psn',?,'playstation-store','22','PlayStation')`, user, user)
	exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,external_game_id) VALUES
		('keep-steam-platform','legacy-owner','pc-windows','steam','keep-steam'),
		('keep-psn-platform','legacy-owner','playstation-5','playstation-store','keep-psn')`)
	for _, fixture := range []struct {
		id    int
		title string
	}{{125624, "Grounded"}, {501, "Malformed"}, {502, "Missing"}} {
		id := fmt.Sprint(fixture.id)
		exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id) VALUES(?,?,'microsoft-store',?,?,?)`,
			"extra-"+id, user, id, fixture.title, fixture.id)
		exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,platforms,manual_igdb_id,match_level)
			SELECT account_id,?,?,ARRAY['xbox-one'],?,'manual' FROM xbox_connections WHERE user_id=?`, id, "extra-"+id, fixture.id, user)
	}

	const root = "/api/sync/xbox"
	const back = root + "/titles/210179407"
	confirm := putAuth(t, app, back+"/match", token, fmt.Sprintf(`{"epoch":%q,"igdb_id":116200}`, epoch))
	if confirm.Code != 204 {
		t.Fatalf("confirm existing IGDB record: %d %s", confirm.Code, confirm.Body)
	}
	title := func(path, credential string) xboxnetwork.TitleView {
		t.Helper()
		got := getAuth(t, app, path, credential)
		var view xboxnetwork.TitleView
		if got.Code != 200 {
			t.Fatalf("read title: %d %s", got.Code, got.Body)
		}
		if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	view := title(back, token)
	if !view.InCollection || view.CollectionLinked || string(view.ExistingPlatforms) != `["xbox-one"]` ||
		!slices.Equal(view.ImportPlatforms, []string{"xbox-one"}) || view.ImportDiagnostic != "" || view.MatchLevel != "manual" {
		t.Fatalf("legacy title metadata: %+v", view)
	}
	res := getAuth(t, app, root+"/discovery", token)
	var discovery xboxnetwork.DiscoveryView
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &discovery) != nil || len(discovery.Titles) != 4 {
		t.Fatal(res.Code, res.Body)
	}
	for _, row := range discovery.Titles {
		switch row.ID {
		case "501":
			if row.ImportDiagnostic != "invalid_platform_metadata" || len(row.ImportPlatforms) != 0 {
				t.Fatal(row)
			}
		case "502":
			if row.ImportDiagnostic != "missing_platform_metadata" || len(row.ImportPlatforms) != 0 {
				t.Fatal(row)
			}
		default:
			if !slices.Equal(row.ImportPlatforms, []string{"xbox-one"}) {
				t.Fatal(row)
			}
		}
	}
	request := func(path string, id int, platform string, enabled bool) *httptest.ResponseRecorder {
		t.Helper()
		return postAuth(t, app, path+"/import", token, fmt.Sprintf(
			`{"epoch":%q,"igdb_id":%d,"platform":%q,"ownership_status":"owned","sync_from_source":%t}`, epoch, id, platform, enabled))
	}
	assertOutcome := func(result *httptest.ResponseRecorder, want string) {
		t.Helper()
		var value xboxnetwork.ImportResult
		if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &value) != nil || value.Outcome != want {
			t.Fatal(result.Code, result.Body)
		}
	}
	if bad := request(back, 116200, "xbox-series", true); bad.Code != 400 {
		t.Fatal(bad.Code, bad.Body)
	}
	if bad := request(root+"/titles/501", 501, "xbox-one", true); bad.Code != 400 {
		t.Fatal(bad.Code, bad.Body)
	}

	// The client submits a batch as independent requests. Exercise CSV and
	// JSON from the same Discovery page, then retry with the same choices.
	assertOutcome(request(back, 116200, "xbox-one", true), "linked")
	assertOutcome(request(root+"/titles/125624", 125624, "xbox-one", false), "imported")
	assertOutcome(request(back, 116200, "xbox-one", true), "ignored")
	assertOutcome(request(root+"/titles/125624", 125624, "xbox-one", false), "ignored")
	linked := title(back, token)
	if linked.ManualHours == nil || *linked.ManualHours != 0 || linked.EffectiveHours == nil || *linked.EffectiveHours != 0 ||
		linked.Seconds == nil || *linked.Seconds != 67020 || linked.SyncEnabled == nil || !*linked.SyncEnabled {
		t.Fatal(linked)
	}
	assertOutcome(request(back, 116200, "xbox-one", false), "linked")
	linked = title(back, token)
	if linked.SyncEnabled == nil || *linked.SyncEnabled || linked.EffectiveHours == nil || *linked.EffectiveHours != 0 {
		t.Fatal(linked)
	}

	if err := usergame.UpdatePlatform(ctx, testDB, usergame.UpdatePlatformParams{
		UserID: user, UserGameID: "legacy-owner", PlatformID: "legacy-xbox", Fields: usergame.PlatformInput{ClearHoursOverride: true},
	}); err != nil {
		t.Fatal(err)
	}
	linked = title(back, token)
	if linked.ManualHours != nil || linked.EffectiveHours == nil || *linked.EffectiveHours != 18.62 {
		t.Fatal(linked)
	}

	var preserved bool
	if err := testDB.NewRaw(`SELECT
		(SELECT count(*)=3 FROM user_game_platforms WHERE user_game_id='legacy-owner')
		AND (SELECT count(*)=2 FROM user_game_platforms WHERE id IN ('keep-steam-platform','keep-psn-platform')
			AND external_game_id IN ('keep-steam','keep-psn'))
		AND (SELECT play_status='in_progress' AND personal_notes='personal notes' AND personal_rating=8 FROM user_games WHERE id='legacy-owner')
		AND (SELECT ownership_status='owned' AND external_game_id='legacy-external' FROM user_game_platforms WHERE id='legacy-xbox')
		AND (SELECT external_game_id IS NULL AND NOT sync_from_source AND hours_played=0 FROM user_game_platforms WHERE id='other-xbox')
		AND (SELECT external_game_id='historical-external' AND sync_from_source AND hours_played=0 FROM user_game_platforms WHERE id='historical-xbox')
		AND (SELECT o.hours_played=18.62 AND o.source_account_id=c.account_id::text FROM progress_observations o
			JOIN xbox_connections c ON c.user_id=? WHERE o.user_game_platform_id='legacy-xbox')
		AND (SELECT igdb_platform_ids='169,48,6,167,49' FROM games WHERE id=116200)`, user).Scan(ctx, &preserved); err != nil || !preserved {
		t.Fatal("collection or historical platform data changed", err)
	}
	if foreign := title(back, otherToken); foreign.CollectionLinked || foreign.IGDB != nil {
		t.Fatal(foreign)
	}

	exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id)
		VALUES('duplicate-title',?,'microsoft-store','210179408','Back 4 Blood',116200)`, user)
	exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,platforms,manual_igdb_id,match_level)
		SELECT account_id,'210179408','duplicate-title',ARRAY['xbox-one'],116200,'manual' FROM xbox_connections WHERE user_id=?`, user)
	conflicted := title(root+"/titles/210179408", token)
	if conflicted.ImportDiagnostic != "platform_linked_to_another_title" || len(conflicted.ImportPlatforms) != 0 {
		t.Fatal(conflicted)
	}
	if bad := request(root+"/titles/210179408", 116200, "xbox-one", true); bad.Code != 400 {
		t.Fatal(bad.Code, bad.Body)
	}
}
