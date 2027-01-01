package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/drzero42/nexorious/internal/services/retro"
	ra "github.com/drzero42/nexorious/internal/services/retroachievements"
	"github.com/google/uuid"
)

func TestConvergence(t *testing.T) {
	for _, order := range []string{"romm-first", "ra-first"} {
		t.Run(order, func(t *testing.T) { exerciseConvergence(t, order == "ra-first") })
	}
}

func exerciseConvergence(t *testing.T, raFirst bool) {
	truncateAllTables(t)
	ctx := t.Context()
	var sessions, ambiguous atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":21}`)
		case "/api/platforms":
			fmt.Fprint(w, `[{"id":1,"slug":"snes","igdb_id":19,"ra_id":3},{"id":2,"slug":"gba","igdb_id":24,"ra_id":5}]`)
		case "/api/collections":
			fmt.Fprint(w, `[{"id":12,"user_id":21,"name":"Physical","rom_ids":[4]}]`)
		case "/api/roms":
			extra := ""
			if ambiguous.Load() {
				extra = `,"ra_hash":"abc","ra_id":88`
			}
			fmt.Fprintf(w, `{"total":6,"offset":0,"items":[
 {"id":1,"platform_id":1,"name":"Same","igdb_id":81001,"ra_hash":"abc","regions":["JP"]},
 {"id":2,"platform_id":1,"name":"Same","igdb_id":81001,"regions":["EU"]},
 {"id":3,"platform_id":2,"name":"Same","igdb_id":81001},
 {"id":4,"platform_id":1,"name":"Same","igdb_id":81002%s},
 {"id":5,"platform_id":1,"name":"Same"},
 {"id":6,"platform_id":1,"name":"Same","igdb_id":81003,"ra_id":8}]}`, extra)
		case "/api/play-sessions":
			if !sessions.Load() {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, `[{"id":1,"rom_id":1,"user_id":21,"start_time":"2026-02-01T10:00:00Z","end_time":"2026-02-01T11:00:00Z","duration_ms":3600000,"updated_at":"2026-02-01T12:00:00Z"},
 {"id":2,"rom_id":2,"user_id":21,"start_time":"2026-02-01T10:15:00Z","end_time":"2026-02-01T10:45:00Z","duration_ms":1800000,"updated_at":"2026-02-01T12:00:00Z"},
 {"id":3,"rom_id":2,"user_id":21,"start_time":"2026-02-02T10:00:00Z","end_time":"2026-02-02T10:30:00Z","duration_ms":1800000,"updated_at":"2026-02-02T12:00:00Z"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.RomMURL = srv.URL
	app := newTestEcho(t, testDB, cfg)
	user, session := setupUserGamesUser(t, testDB, app, "converge")
	other, second := setupUserGamesUser(t, testDB, app, "foreign")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(query, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int, from string, args ...any) {
		t.Helper()
		var n int
		if err := testDB.NewRaw("SELECT count(*) FROM "+from, args...).Scan(ctx, &n); err != nil || n != want {
			t.Fatalf("%s got %d want %d: %v", from, n, want, err)
		}
	}
	exec(`INSERT INTO games(id,title,igdb_platform_ids) VALUES(81001,'Same','[19,24]'),(81002,'Edition','[19]'),(81003,'Different','[19]')`)
	exec(`INSERT INTO user_games(id,user_id,game_id,play_status,personal_notes) VALUES('keep',?,81001,'playing','remember'),('other',?,81001,'not_started',NULL)`, user, other)
	exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront) VALUES
 ('existing','keep','nintendo-snes','romm'),('foreign','other','nintendo-snes','physical')`)
	fixture := &raFixture{key: uuid.NewString()}
	achievements := retro.Achievements{DB: testDB, Cipher: testEncrypter, Client: ra.New(ratelimit.NewLocal(1000, 100), fixture, "test")}
	roms := retro.Service{DB: testDB, Cipher: testEncrypter, Base: srv.URL}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(achievements.Test(ctx, user, "Alice", fixture.key))
	must(roms.Test(ctx, user, "rmm_"+uuid.NewString(), 12))
	count(0, "retro_connections")
	must(achievements.Connect(ctx, user, "Alice", fixture.key))
	must(roms.Connect(ctx, user, "rmm_"+uuid.NewString(), 12))
	if raFirst {
		must(achievements.Sync(ctx, user))
		count(1, "user_games WHERE user_id=?", user)
		must(roms.Sync(ctx, user))
	} else {
		must(roms.Sync(ctx, user))
		must(achievements.Sync(ctx, user))
	}
	count(3, "user_games WHERE user_id=?", user)
	count(2, "user_game_platforms WHERE user_game_id='keep'")
	count(1, "user_games WHERE id='keep' AND personal_notes='remember' AND play_status='playing'")
	count(1, "retro_metrics WHERE copy_id='existing' AND time_source='ra_cumulative' AND selected_ms=3750000 AND earned=2 AND total=3")
	count(1, "user_game_platforms WHERE id='existing' AND achievements_unlocked=2 AND achievements_total=3 AND hours_played=1.04")
	count(1, "retro_links WHERE external_id=5 AND match_state='pending'")
	count(1, "retro_links WHERE external_id=8 AND match_state='conflict'")
	count(1, "retro_observations WHERE value->>'duration_state'='absent'")
	sessions.Store(true)
	must(roms.Sync(ctx, user))
	fixture.upgraded = true
	must(achievements.Sync(ctx, user))
	must(roms.Sync(ctx, user))
	count(1, "retro_metrics WHERE copy_id='existing' AND time_source='romm_estimated' AND selected_ms=5400000 AND cumulative_seconds=3750")
	count(3, "retro_events")
	count(1, "retro_observations WHERE value->>'duration_state'='null'")
	count(1, "retro_observations WHERE value->>'seconds'='3750' AND superseded_at IS NOT NULL")
	count(1, "retro_ra_progress WHERE earned=2 AND hardcore=2 AND softcore_only=0")
	const overview = "/api/sync/romm/overview?view="
	for _, invalid := range []string{"-1", "abc", "9999999999999999999999999"} {
		if r := getAuth(t, app, overview+"titles&provider=romm&offset="+invalid, session); r.Code != http.StatusBadRequest {
			t.Fatalf("invalid offset accepted: %d", r.Code)
		}
	}
	for view, want := range map[string]string{"status": "last_success_at", "titles&game=keep": "romm_estimated", "titles&provider=romm": "JP", "copies&provider=retroachievements&id=7": "existing", "achievements&id=7": "hardcore_at"} {
		r := getAuth(t, app, overview+view, session)
		if r.Code != 200 || !strings.Contains(r.Body.String(), want) || strings.Contains(r.Body.String(), fixture.key) || strings.Contains(r.Body.String(), "credentials_cipher") {
			t.Fatalf("overview %s status %d", view, r.Code)
		}
		if view != "status" && strings.TrimSpace(getAuth(t, app, overview+view, second).Body.String()) != "[]" {
			t.Fatal("cross-account data")
		}
	}
	for _, provider := range []string{"romm", "retroachievements"} {
		r := getAuth(t, app, "/api/user-games?platform=nintendo-snes&storefront=source:"+provider, session)
		if r.Code != 200 || !strings.Contains(r.Body.String(), "retro_sources") {
			t.Fatalf("source filter %s status %d", provider, r.Code)
		}
	}
	count(1, "user_game_platforms WHERE id='existing' AND hours_played=1.5 AND achievements_unlocked=2")
	sessions.Store(false)
	must(roms.Sync(ctx, user))
	count(1, "user_game_platforms WHERE id='existing' AND hours_played=1.5")
	ambiguous.Store(true)
	must(roms.Sync(ctx, user))
	count(1, "retro_links WHERE external_id=7 AND match_state='conflict'")
	// The conflicting hash also affects ROM 1. Only ROM 2 remains certain.
	count(1, "retro_links WHERE external_id=1 AND match_state='conflict'")
	count(1, "retro_metrics WHERE copy_id='existing' AND session_ms=3600000 AND time_source='romm_measured'")
	count(1, "user_game_platforms WHERE id='existing' AND achievements_unlocked IS NULL AND hours_played=1")
	rec := postAuth(t, app, "/api/sync/romm/association", session, `{"provider":"romm","external_id":1,"user_game_platform_id":"existing"}`)
	if rec.Code != 204 {
		t.Fatal("ROM correction", rec.Code)
	}
	count(1, "user_game_platforms WHERE id='existing' AND achievements_unlocked IS NULL AND hours_played=1.5")
	var physical, gba string
	must(testDB.NewRaw("SELECT id FROM user_game_platforms WHERE storefront='physical' AND id<>'foreign'").Scan(ctx, &physical))
	must(testDB.NewRaw("SELECT id FROM user_game_platforms WHERE platform='nintendo-game-boy-advance'").Scan(ctx, &gba))
	decide := func(want int, auth, copy string) {
		t.Helper()
		body := fmt.Sprintf(`{"provider":"retroachievements","external_id":7,"user_game_platform_id":%q}`, copy)
		rec := postAuth(t, app, "/api/sync/romm/association", auth, body)
		if rec.Code != want {
			t.Fatalf("association %d expected %d", rec.Code, want)
		}
	}
	decide(409, session, "foreign")
	decide(409, second, "existing")
	decide(409, session, gba)
	decide(204, session, physical)
	count(1, "user_game_platforms WHERE id=? AND achievements_unlocked=2 AND hours_played=1.04", physical)
	decide(204, session, "existing")
	must(roms.Sync(ctx, user))
	must(achievements.Sync(ctx, user))
	count(1, "user_game_platforms WHERE id=? AND achievements_unlocked IS NULL AND hours_played IS NULL", physical)
	count(1, "user_game_platforms WHERE id='existing' AND achievements_unlocked=2 AND hours_played=1.5")
	count(2, "retro_links WHERE match_method='manual' AND user_game_platform_id='existing'")
	count(1, "user_game_platforms WHERE id='foreign' AND hours_played IS NULL AND achievements_unlocked IS NULL")
	count(1, "user_games WHERE id='keep' AND play_status='playing' AND personal_notes='remember'")
	// RK already holds a second, physical copy and a digital copy tracked
	// by a different storefront. Neither its identity nor its hours may move.
	exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,hours_played)
 VALUES('boxed','keep','nintendo-snes','physical',12)`)
	exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id)
 VALUES('digital-game',?,'nintendo-eshop','original-42','Same',81001)`, user)
	exec(`UPDATE user_game_platforms SET storefront='nintendo-eshop',external_game_id='digital-game',hours_played=27 WHERE id=?`, gba)
	must(roms.Sync(ctx, user))
	count(3, "user_game_platforms WHERE user_game_id='keep'")
	count(1, "retro_links WHERE external_id=3 AND user_game_platform_id=? AND match_state='matched'", gba)
	count(1, "user_game_platforms WHERE id='boxed' AND hours_played=12 AND achievements_unlocked IS NULL")
	decide(204, session, "boxed")
	count(1, "retro_metrics WHERE copy_id='boxed' AND cumulative_seconds=3750 AND selected_ms IS NULL")
	count(1, "user_game_platforms WHERE id='boxed' AND hours_played=12 AND achievements_unlocked=2")
	decide(204, session, "existing")
	count(1, "user_game_platforms WHERE id='boxed' AND hours_played=12 AND achievements_unlocked IS NULL")
	count(1, "user_game_platforms WHERE external_game_id='digital-game' AND hours_played=27")
	exec("UPDATE external_games SET resolved_igdb_id=81002 WHERE id='digital-game'")
	must(roms.Sync(ctx, user))
	count(1, "retro_links WHERE external_id=3 AND match_state='conflict'")
	count(1, "user_game_platforms WHERE external_game_id='digital-game' AND hours_played=27")
	exec("UPDATE progress_manual_overrides SET hours_played=0,achievements_unlocked=1,achievements_total=4 WHERE user_game_platform_id='existing'")
	must(achievements.Sync(ctx, user))
	count(1, "user_game_platforms WHERE id='existing' AND hours_played=0 AND achievements_unlocked=1 AND achievements_total=4")
	count(1, "progress_observations WHERE user_game_platform_id='existing' AND hours_played=1.5 AND achievements_unlocked=2")
	if postAuth(t, app, "/api/sync/romm/disconnect?provider=romm", session, "{}").Code != 204 {
		t.Fatal("disconnect")
	}
	count(1, "retro_connections WHERE credentials_cipher='' AND provider='romm'")
	count(6, "retro_titles WHERE connection_id IN (SELECT id FROM retro_connections WHERE provider='romm')")
}
