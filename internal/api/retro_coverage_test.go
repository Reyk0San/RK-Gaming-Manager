package api_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/google/uuid"
)

func TestRetroCoverageAndEditions(t *testing.T) {
	truncateAllTables(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected provider write")
			w.WriteHeader(405)
			return
		}
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":7}`)
		case "/api/platforms":
			fmt.Fprint(w, `[{"id":1,"slug":"nds","igdb_id":20,"ra_id":18}]`)
		case "/api/collections":
			fmt.Fprint(w, `[{"id":9,"name":"Physical","user_id":7,"rom_ids":[]}]`)
		case "/api/roms":
			fmt.Fprint(w, `{"total":4,"offset":0,"items":[
 {"id":79,"platform_id":1,"name":"SoulSilver","igdb_id":1520,"ra_id":7212,"ra_hash":"ABC","rom_user":{"user_id":7,"rom_id":79,"completion":0}},
 {"id":80,"platform_id":1,"name":"SoulSilver","fs_name":"SoulSilver_apfix.nds","rom_user":{"user_id":7,"rom_id":80,"completion":null}},
 {"id":81,"platform_id":1,"name":"Same"},
 {"id":82,"platform_id":1,"name":"Same","rom_user":{"user_id":7,"rom_id":82,"completion":54}}]}`)
		case "/api/play-sessions":
			fmt.Fprint(w, `[{"id":1,"rom_id":79,"user_id":7,"start_time":"2026-02-01T10:00:00Z","end_time":"2026-02-01T11:00:00Z","duration_ms":3600000,"updated_at":"2026-02-01T12:00:00Z"},
 {"id":2,"rom_id":79,"user_id":7,"start_time":"2026-02-01T10:30:00Z","end_time":"2026-02-01T11:30:00Z","duration_ms":3600000,"updated_at":"2026-02-01T12:00:00Z"},
 {"id":3,"rom_id":79,"user_id":7,"start_time":"2026-02-03T23:59:30Z","end_time":"2026-02-04T00:00:30Z","duration_ms":46725,"updated_at":"2026-02-04T01:00:00Z"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.RomMURL = srv.URL
	app := newTestEcho(t, testDB, cfg)
	user, session := setupUserGamesUser(t, testDB, app, "coverage")
	other, second := setupUserGamesUser(t, testDB, app, "separate")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(q, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	check := func(n int, q string, args ...any) {
		t.Helper()
		var got int
		if err := testDB.NewRaw("SELECT count(*) FROM "+q, args...).Scan(ctx, &got); err != nil || got != n {
			t.Fatalf("%s: %v count %d want %d", q, err, got, n)
		}
	}
	exec(`INSERT INTO games(id,title,igdb_platform_ids) VALUES(1520,'SoulSilver','[20]'),(99901,'Separate','[20]'),(99902,'Wrong platform','[19]'),(99903,'Physical','[20]')`)
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter}
	if err := svc.Connect(ctx, user, "rmm_"+uuid.NewString(), 9); err != nil {
		t.Fatal(err)
	}
	ra := uuid.NewString()
	exec(`INSERT INTO retro_connections(id,user_id,provider,base_url,external_account_id,credentials_cipher)
 VALUES(?,?,'retroachievements','https://example.invalid',1,'fixture')`, ra, user)
	exec("INSERT INTO retro_platforms(connection_id,external_id,slug,ra_id) VALUES(?,18,'DS',18)", ra)
	exec(`INSERT INTO retro_titles(connection_id,external_id,platform_id,title,ra_id,variant_data)
 VALUES(?,7212,18,'HeartGold',7212,'{}'),(?,39076,18,'SoulSilver',39076,'{}'),(?,90001,18,'Same',90001,'{}')`, ra, ra, ra)
	exec(`INSERT INTO retro_ra_progress(connection_id,external_id,total,earned,hardcore,playtime_seconds,fingerprint,hashes)
 VALUES(?,7212,125,0,0,0,'{}','{abc}'),(?,39076,20,2,1,7200,'{}','{abc}'),(?,90001,10,0,0,0,'{}','{}')`, ra, ra, ra)
	exec(`INSERT INTO retro_observations(connection_id,external_id,metric,value,observed_at) VALUES(?,39076,'ra_progress','{"kind":"cumulative","seconds":7200,"duration_state":"reported"}','2026-02-02T00:00:00Z')`, ra)
	syncLibrary := func() {
		t.Helper()
		if err := svc.Sync(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	syncLibrary()
	check(1, "retro_links WHERE external_id=7212 AND match_state='conflict'")
	check(1, "retro_links WHERE external_id=39076 AND match_state='conflict'")
	// Even without competing hash evidence, the stale direct claim cannot link the wrong edition.
	exec("UPDATE retro_ra_progress SET hashes=NULL WHERE external_id=39076")
	syncLibrary()
	check(1, "retro_links WHERE external_id=7212 AND match_state='conflict' AND user_game_platform_id IS NULL")
	exec("UPDATE retro_ra_progress SET hashes='{abc}' WHERE external_id=39076")
	syncLibrary()
	check(1, "retro_metrics WHERE session_ms=5446725 AND session_estimated AND selected_ms=5446725")
	for i, state := range []string{"ambiguous_zero", "null", "absent", "reported"} {
		check(1, "retro_titles WHERE external_id=? AND variant_data->>'completion_state'=?", 79+i, state)
	}
	var copyID string
	if err := testDB.NewRaw("SELECT user_game_platform_id FROM retro_links WHERE external_id=79").Scan(ctx, &copyID); err != nil {
		t.Fatal(err)
	}
	post := func(auth, body string, want int) {
		t.Helper()
		r := postAuth(t, app, "/api/sync/romm/association", auth, body)
		if r.Code != want {
			t.Fatalf("%s: %d %s", body, r.Code, r.Body.String())
		}
	}
	post(session, `{"provider":"retroachievements","external_id":7212,"exclude":true}`, 204)
	post(session, fmt.Sprintf(`{"provider":"retroachievements","external_id":7212,"user_game_platform_id":%q}`, copyID), 409)
	post(session, fmt.Sprintf(`{"provider":"retroachievements","external_id":39076,"user_game_platform_id":%q}`, copyID), 204)
	post(session, fmt.Sprintf(`{"provider":"romm","external_id":80,"user_game_platform_id":%q}`, copyID), 204)
	const add = `{"provider":"romm","external_id":81,"create_igdb_id":99901,"storefront":"romm"}`
	post(second, add, 409)
	post(session, strings.Replace(add, "99901", "99902", 1), 409)
	post(session, strings.Replace(add, "81", "79", 1), 409)
	post(session, add, 204)
	post(session, add, 409)
	post(session, `{"provider":"retroachievements","external_id":90001,"create_igdb_id":99903,"storefront":"physical"}`, 204)
	syncLibrary()
	syncLibrary()
	check(0, "user_games WHERE user_id=?", other)
	check(3, "user_games WHERE user_id=?", user)
	check(1, "retro_links WHERE external_id=7212 AND match_method='excluded' AND decided_at IS NOT NULL")
	check(2, "retro_links WHERE external_id IN (79,80) AND match_state='matched' AND igdb_id=1520 AND user_game_platform_id=?", copyID)
	check(1, "retro_links WHERE external_id=82 AND match_state='pending'")
	check(1, "retro_metrics WHERE ra_id=90001 AND selected_ms=0 AND time_source='ra_cumulative'")
	check(1, "retro_metrics WHERE ra_id=39076 AND selected_ms=7246725 AND time_source='retro_combined' AND earned=2 AND total=20 AND first_session='2026-02-01T10:00:00Z' AND last_session='2026-02-04T00:00:30Z'")
	for _, suffix := range []string{"down", "up"} {
		script, err := migrations.FS.ReadFile("20261029000015_retro_coverage." + suffix + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = testDB.ExecContext(ctx, string(script)); err != nil {
			t.Fatal(err)
		}
		check(1, "retro_links WHERE external_id=7212 AND match_method='excluded' AND decided_at IS NOT NULL")
		check(1, "retro_links WHERE external_id=39076 AND match_method='manual' AND user_game_platform_id=?", copyID)
		check(3, "retro_events")
		if suffix == "down" {
			check(1, "retro_metrics WHERE ra_id=39076 AND selected_ms=3646725")
		}
	}
	check(1, "retro_metrics WHERE ra_id=39076 AND selected_ms=7246725")
	check(1, "retro_events WHERE duration_ms=46725 AND external_event_key='session:3'")
	exec("UPDATE retro_observations SET observed_at='2026-02-05T00:00:00Z' WHERE metric='ra_progress'")
	check(1, "retro_metrics WHERE ra_id=39076 AND selected_ms=7200000 AND time_source='ra_cumulative'")
	exec("UPDATE retro_ra_progress SET playtime_seconds=NULL WHERE external_id=90001")
	check(1, "retro_metrics WHERE ra_id=90001 AND selected_ms IS NULL AND time_source='unknown'")
}
