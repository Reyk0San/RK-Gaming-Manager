package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		query, _ := io.ReadAll(r.Body)
		if strings.Contains(string(query), "id = 85001;") {
			fmt.Fprint(w, `[{"id":85001,"name":"Original","summary":"Provider","first_release_date":946684800,"cover":{"image_id":"co123"},"genres":[{"name":"Platform"}],"involved_companies":[{"developer":true,"company":{"name":"Dev"}},{"publisher":true,"company":{"name":"Pub"}}],"platforms":[{"id":19,"name":"SNES"}]}]`)
			return
		}
		fmt.Fprint(w, `[{"id":85002,"name":"B","platforms":[{"id":24,"name":"Game Boy Advance"}]}]`)
	}))
	defer catalog.Close()
	cfg.IGDBClientID, cfg.IGDBClientSecret = uuid.NewString(), uuid.NewString()
	client := igdb.NewClientWithTokenURL(cfg, catalog.URL+"/oauth2/token", ratelimit.NewLocal(100, 100))
	client.SetAPIURLForTest(catalog.URL)
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter, Catalog: client}
	var queue []tasks.MetadataFetchArgs
	worker := tasks.RomMWorker{Service: svc, EnqueueMetadata: func(_ context.Context, a tasks.MetadataFetchArgs) error { queue = append(queue, a); return nil }}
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
	if len(queue) != 2 || !queue[0].Retro || queue[0].GameID != 85001 || queue[1].GameID != 85002 {
		t.Fatalf("expected one job per matched game: %v", queue)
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
	// An existing catalog row has a custom title and description. Use the
	// IGDB file cache so no requests can reach the real media service.
	if _, err := testDB.ExecContext(ctx, "UPDATE games SET description='Custom' WHERE id=85001"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "cover_art"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cover_art", "co123.jpg"), []byte("cache"), 0600); err != nil {
		t.Fatal(err)
	}
	fetch := tasks.MetadataFetchWorker{DB: testDB, StoragePath: root, IGDBClient: client}
	for _, args := range []tasks.MetadataFetchArgs{queue[0], queue[0], {Retro: true, GameID: 99999}} {
		if err := fetch.Work(ctx, &river.Job[tasks.MetadataFetchArgs]{JobRow: &rivertype.JobRow{MaxAttempts: 3}, Args: args}); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 2 {
		t.Fatal("unnecessary metadata requests", requests.Load())
	}
	count(1, "games WHERE id=85001 AND title='A' AND description='Custom' AND genre='Platform' AND developer='Dev' AND publisher='Pub' AND release_date='2000-01-01' AND cover_art_url='/static/cover_art/co123.jpg'")
	count(1, "user_game_platforms WHERE storefront='romm' AND hours_played=9")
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

// Reproduce a catalog populated by the pre-E2 importer, with the original
// IDs already resolved. Providers and cover storage are entirely isolated.
func TestRetroMetadataBackfill(t *testing.T) {
	truncateAllTables(t)
	ctx := t.Context()
	var items []map[string]any
	for i := 1; i <= 83; i++ {
		items = append(items, map[string]any{"id": i, "name": "ROM", "platform_id": 8, "igdb_id": 86000 + i})
	}
	var mode atomic.Int32
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":7}`)
		case "/api/platforms":
			fmt.Fprint(w, `[{"id":8,"slug":"snes","igdb_id":19}]`)
		case "/api/collections":
			fmt.Fprint(w, `[{"id":9,"user_id":7,"name":"Boxed","rom_ids":[]}]`)
		case "/api/roms":
			if err := json.NewEncoder(w).Encode(map[string]any{"total": 83, "offset": 0, "items": items}); err != nil {
				t.Error(err)
			}
		case "/api/play-sessions":
			fmt.Fprint(w, "[]")
		case "/oauth2/token":
			fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, uuid.NewString())
		case "/games":
			calls.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			_, filter, _ := strings.Cut(string(body), "where id = ")
			var id int
			if _, err := fmt.Sscanf(filter, "%d;", &id); err != nil {
				t.Error(err)
				return
			}
			switch mode.Load() {
			case 1:
				fmt.Fprint(w, "[]")
				return
			case 2:
				w.WriteHeader(503)
				return
			case 3:
				id++
			}
			fmt.Fprintf(w, `[{"id":%d,"name":"Provider","summary":"Summary","first_release_date":946684800,"cover":{"image_id":"co123"},"genres":[{"name":"RPG"}],"involved_companies":[{"developer":true,"company":{"name":"Dev"}},{"publisher":true,"company":{"name":"Pub"}}],"platforms":[{"id":19,"name":"SNES"}]}]`, id)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.RomMURL = srv.URL
	app := newTestEchoPool(t, testDB, cfg)
	user, _ := setupUserGamesUser(t, testDB, app, "retro-backfill")
	if _, err := testDB.ExecContext(ctx, `INSERT INTO games(id,title,igdb_platform_ids) SELECT i,'Local '||i,'[19]' FROM generate_series(86001,86083) i`); err != nil {
		t.Fatal(err)
	}
	cfg.IGDBClientID, cfg.IGDBClientSecret = uuid.NewString(), uuid.NewString()
	client := igdb.NewClientWithTokenURL(cfg, srv.URL+"/oauth2/token", ratelimit.NewLocal(1000, 100))
	client.SetAPIURLForTest(srv.URL)
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter, Catalog: client}
	if err := svc.Connect(ctx, user, "rmm_"+uuid.NewString(), 9); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	var queue []tasks.MetadataFetchArgs
	worker := tasks.RomMWorker{Service: svc, EnqueueMetadata: func(_ context.Context, a tasks.MetadataFetchArgs) error { queue = append(queue, a); return nil }}
	job := &river.Job[tasks.RomMArgs]{JobRow: &rivertype.JobRow{ID: 82002}, Args: tasks.RomMArgs{UserID: user}}
	if err := worker.Work(ctx, job); err != nil || len(queue) != 83 {
		t.Fatalf("backfill %v, queued %d", err, len(queue))
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "cover_art"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cover_art", "co123.jpg"), []byte("cache"), 0600); err != nil {
		t.Fatal(err)
	}
	fetch := tasks.MetadataFetchWorker{DB: testDB, StoragePath: root, IGDBClient: client}
	run := func(a tasks.MetadataFetchArgs) error {
		return fetch.Work(ctx, &river.Job[tasks.MetadataFetchArgs]{JobRow: &rivertype.JobRow{MaxAttempts: 3}, Args: a})
	}
	for _, state := range []int32{1, 2, 3} {
		mode.Store(state)
		if err := run(queue[0]); (err == nil) != (state == 1) {
			t.Fatalf("mode %d: %v", state, err)
		}
	}
	mode.Store(0)
	for _, a := range queue {
		if err := run(a); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := testDB.NewRaw(`SELECT count(*) FROM games WHERE id BETWEEN 86001 AND 86083 AND title='Local '||id AND description='Summary' AND genre='RPG' AND cover_art_url='/static/cover_art/co123.jpg'`).Scan(ctx, &n); err != nil || n != 83 {
		t.Fatalf("filled %d: %v", n, err)
	}
	queue = nil
	if err := worker.Work(ctx, job); err != nil || len(queue) != 0 || calls.Load() != 86 {
		t.Fatalf("repeat %v: queue %d calls %d", err, len(queue), calls.Load())
	}
}

func TestRomMMigration(t *testing.T) {
	rollback := errors.New("rollback")
	err := testDB.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		// Unwind dependent views before exercising the RomM round trip.
		for _, file := range []string{"20261029000015_retro_coverage.down.sql", "20261029000013_retro_convergence.down.sql", "20261029000012_retroachievements.down.sql", "20261029000011_romm.down.sql", "20261029000011_romm.up.sql", "20261029000012_retroachievements.up.sql", "20261029000013_retro_convergence.up.sql", "20261029000015_retro_coverage.up.sql"} {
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

func TestAccountRetroSyncExclusion(t *testing.T) {
	q := newTestRiverClient(t)
	ctx := context.Background()
	user := uuid.NewString()
	first, err := q.Insert(ctx, tasks.RomMArgs{UserID: user}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []river.JobArgs{tasks.AchievementsArgs{UserID: user}, tasks.RomMArgs{UserID: user}} {
		second, err := q.Insert(ctx, args, nil)
		if err != nil || !second.UniqueSkippedAsDuplicate || second.Job.ID != first.Job.ID || second.Job.Kind != first.Job.Kind {
			t.Fatalf("expected same active job: %v %v", second, err)
		}
	}
	other, err := q.Insert(ctx, tasks.AchievementsArgs{UserID: uuid.NewString()}, nil)
	if err != nil || other.UniqueSkippedAsDuplicate {
		t.Fatalf("blocked another user: %v", err)
	}
	if _, err := q.JobCancel(ctx, first.Job.ID); err != nil {
		t.Fatal(err)
	}
	next, err := q.Insert(ctx, tasks.AchievementsArgs{UserID: user}, nil)
	if err != nil || next.UniqueSkippedAsDuplicate {
		t.Fatalf("blocked after cancellation: %v", err)
	}
}
