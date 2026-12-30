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
			fmt.Fprint(w, `[{"id":1,"user_id":7,"rom_id":1,"device_id":"pc","start_time":"2026-01-01T10:00:00Z","end_time":"2026-01-01T11:00:00Z","duration_ms":1800000,"updated_at":"2026-01-01T11:00:00Z"},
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
	if _, err := testDB.ExecContext(ctx, "INSERT INTO games(id,title,igdb_platform_ids) VALUES(85001,'A','[19]'),(85002,'B','[24]')"); err != nil {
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
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter}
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
	count(1, "retro_connections WHERE credentials_cipher<>? AND user_id=?", token, user)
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
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=9")
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=1.5")
}

func TestRomMMigration(t *testing.T) {
	rollback := errors.New("rollback")
	err := testDB.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		for _, direction := range []string{"down", "up"} {
			src, err := migrations.FS.ReadFile("20261029000011_romm." + direction + ".sql")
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
