package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/uptrace/bun"
)

func TestRomMImport(t *testing.T) {
	truncateAllTables(t)
	ctx := t.Context()
	token := "rmm_" + uuid.NewString()
	var partial atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":7}`)
		case "/api/platforms":
			fmt.Fprint(w, `[{"id":8,"slug":"snes","igdb_id":19},{"id":9,"slug":"gba"},{"id":10,"slug":"unknown"}]`)
		case "/api/roms":
			fmt.Fprint(w, `{"total":7,"offset":0,"items":[
 {"id":1,"name":"A","regions":["EU"],"platform_id":8,"igdb_id":85001,"ra_id":10,"ra_hash":"abc","rom_user":{"user_id":7,"rom_id":1,"completion":52,"last_played":"2026-01-01T10:00:00Z","status":null}},
 {"id":2,"name":"A Japan","platform_id":8,"regions":["JP"],"ra_id":10},
 {"id":3,"name":"A copy","platform_id":8,"ra_hash":"ABC"},
 {"id":4,"name":"B","platform_id":9,"igdb_id":85002},
 {"id":5,"name":"C","platform_id":10,"igdb_id":85001},
 {"id":6,"name":"Wrong platform","platform_id":9,"igdb_id":85001},
 {"id":7,"name":"Unknown hash","platform_id":8,"ra_hash":"def"}]}`)
		case "/api/collections":
			fmt.Fprint(w, `[{"id":9,"user_id":7,"name":"Boxed","rom_ids":[4,4]},{"id":11,"user_id":8,"name":"Shared","rom_ids":[1]}]`)
		case "/api/play-sessions":
			if partial.Load() {
				fmt.Fprint(w, `[{"id":4}]`)
				return
			}
			fmt.Fprint(w, `[{"id":1,"user_id":7,"rom_id":1,"device_id":"pc","start_time":"2026-01-01T10:00:00","end_time":"2026-01-01T11:00:00","duration_ms":1800000,"updated_at":"2026-01-01T11:00:02"},
 {"id":2,"user_id":7,"rom_id":2,"start_time":"2026-01-02T10:00:00Z","end_time":"2026-01-02T11:00:00Z","duration_ms":3600000,"updated_at":"2026-01-02T11:00:00Z"},
 {"id":3,"user_id":7,"rom_id":4,"start_time":"2026-01-03T10:00:00Z","end_time":"2026-01-03T10:01:00Z","duration_ms":0,"updated_at":"2026-01-03T10:01:00Z"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.RomMURL = srv.URL
	app := newTestEchoPool(t, testDB, cfg)
	user, session := setupUserGamesUser(t, testDB, app, "romm-owner")
	other, second := setupUserGamesUser(t, testDB, app, "romm-second")
	if _, err := testDB.ExecContext(ctx, "INSERT INTO games(id,title,igdb_platform_ids) VALUES(85001,'A','[19]')"); err != nil {
		t.Fatal(err)
	}
	const path = "/api/sync/romm/"
	if rec := postAuth(t, app, path+"connect", session, fmt.Sprintf(`{"token":%q,"physical_collection_id":9}`, token)); rec.Code != 204 {
		t.Fatal(rec.Code)
	}
	if rec := postAuth(t, app, path+"sync", second, "{}"); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	a := postAuth(t, app, path+"sync", session, "{}")
	b := postAuth(t, app, path+"sync", session, "{}")
	if a.Code != 202 || b.Code != 202 || a.Body.String() != b.Body.String() {
		t.Fatal("queue deduplication", a.Code, b.Code)
	}
	var requests atomic.Int32
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, uuid.NewString())
			return
		}
		requests.Add(1)
		fmt.Fprint(w, `[{"id":85002,"name":"B","platforms":[{"id":24,"name":"Game Boy Advance"}]}]`)
	}))
	defer catalog.Close()
	cfg.IGDBClientID, cfg.IGDBClientSecret = uuid.NewString(), uuid.NewString()
	client := igdb.NewClientWithTokenURL(cfg, catalog.URL+"/oauth2/token", ratelimit.NewLocal(100, 100))
	client.SetAPIURLForTest(catalog.URL)
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter, Catalog: client}
	worker := tasks.RomMWorker{Service: svc}
	job := &river.Job[tasks.RomMArgs]{JobRow: &rivertype.JobRow{ID: 82001}, Args: tasks.RomMArgs{UserID: user}}
	if err := worker.Work(ctx, job); err != nil {
		t.Fatal(err)
	}
	count := func(want int, query string, args ...any) {
		t.Helper()
		var n int
		if err := testDB.NewRaw("SELECT count(*) FROM "+query, args...).Scan(ctx, &n); err != nil || n != want {
			t.Fatalf("%s: %d want %d err=%v", query, n, want, err)
		}
	}
	count(1, "retro_connections WHERE credentials_cipher LIKE 'enc:v1:%' AND user_id=?", user)
	count(1, "user_game_platforms WHERE platform='nintendo-snes' AND storefront='romm' AND hours_played=1.5")
	count(1, "user_game_platforms WHERE platform='nintendo-game-boy-advance' AND storefront='physical' AND hours_played=0")
	count(0, "user_games WHERE user_id=?", other)
	if _, err := testDB.ExecContext(ctx, "UPDATE progress_manual_overrides SET hours_played=9 WHERE user_game_platform_id IN (SELECT id FROM user_game_platforms WHERE storefront='romm')"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=9")
	count(7, "retro_titles")
	count(4, "retro_links WHERE match_state='matched'")
	count(2, "retro_links WHERE match_state='pending'")
	count(1, "retro_links WHERE match_state='conflict'")
	count(1, "retro_collection_memberships")
	count(3, "retro_events")
	count(3, "retro_observations")
	count(1, "retro_observations WHERE metric='status' AND value='null'::jsonb")
	count(1, "retro_observations WHERE metric='completion' AND value='52'::jsonb")
	count(1, "retro_links WHERE match_method='ra_hash+ra_id'")
	count(1, "retro_links WHERE match_method='ra_id'")
	count(1, "retro_links WHERE external_id=7 AND match_state='pending'")
	count(1, "retro_events WHERE duration_ms=0")
	count(1, "retro_events WHERE device_id='pc' AND duration_ms=1800000")
	count(1, "retro_events WHERE device_id='pc' AND started_at='2026-01-01 10:00:00+00' AND ended_at='2026-01-01 11:00:00+00' AND source_updated_at='2026-01-01 11:00:02+00'")
	count(1, "retro_titles WHERE variant_data->'regions'='[\"JP\"]'::jsonb")
	count(2, "user_games")
	partial.Store(true)
	if err := svc.Sync(ctx, user); !errors.Is(err, romm.ErrPartial) {
		t.Fatal(err)
	}
	count(3, "retro_events")
	partial.Store(false)
	if err := svc.Connect(ctx, other, token, 9); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, other); err != nil {
		t.Fatal(err)
	}
	count(2, "user_games WHERE user_id=?", other)
	count(6, "retro_events")
	if requests.Load() != 1 {
		t.Fatal("IGDB lookup repeated", requests.Load())
	}
	if err := svc.Connect(ctx, other, token, 11); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, other); !errors.Is(err, romm.ErrPartial) {
		t.Fatal("foreign physical collection accepted", err)
	}
	count(2, "retro_collection_memberships")
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=9")
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=1.5")
}

func TestRomMMigration(t *testing.T) {
	rollback := errors.New("rollback")
	err := testDB.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		// Unwind dependent views before exercising the RomM round trip.
		for _, file := range []string{"20261029000013_retro_convergence.down.sql", "20261029000012_retroachievements.down.sql", "20261029000011_romm.down.sql", "20261029000011_romm.up.sql", "20261029000012_retroachievements.up.sql", "20261029000013_retro_convergence.up.sql"} {
			src, err := migrations.FS.ReadFile(file)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, string(src)); err != nil {
				return err
			}
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
}
