package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/retro"
	"github.com/drzero42/nexorious/internal/services/romm"
	"github.com/google/uuid"
)

// Reproduce the seven unmapped groups without copying the user's library.
func TestRomMIdentification(t *testing.T) {
	truncateAllTables(t)
	ctx := t.Context()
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
			t.Errorf("%s: got %d want %d err=%v", from, n, want, err)
		}
	}
	var systems []romm.Platform
	var titles []romm.ROM
	for i, v := range []struct {
		slug                               string
		system, console, total, identified int
	}{
		{"sms", 64, 11, 12, 12}, {"neo-geo-pocket-color", 120, 14, 12, 9}, {"sfam", 58, 3, 7, 5},
		{"gamegear", 35, 15, 5, 5}, {"neo-geo-pocket", 119, 14, 3, 2}, {"genesis-slash-megadrive", 29, 0, 25, 0}, {"NS2", 508, 0, 5, 0},
	} {
		p := romm.Platform{ID: i + 1, Slug: v.slug, RA: v.console}
		if v.console != 0 {
			p.IGDB = v.system
		}
		systems = append(systems, p)
		for j := 0; j < v.total; j++ {
			r := romm.ROM{ID: 1000 + len(titles), Name: "Same title", Platform: p.ID, File: "Same title"}
			if j < v.identified {
				r.IGDB = 91000 + len(titles)
				exec("INSERT INTO games(id,title,igdb_platform_ids) VALUES(?,'Same title',?)", r.IGDB, fmt.Sprintf("[%d]", v.system))
			}
			titles = append(titles, r)
		}
	}
	systems = append(systems, romm.Platform{ID: 8, Slug: "gb", RA: 4}, romm.Platform{ID: 9, Slug: "ps5", IGDB: 167}, romm.Platform{ID: 10, Slug: "gbc", RA: 6}, romm.Platform{ID: 11, Slug: "switch"})
	titles = append(titles,
		romm.ROM{ID: 2, Platform: 10, File: "Adventure.gbc", IGDB: 1027, RA: 5371},
		romm.ROM{ID: 234, Platform: 10, File: "Adventure.SAV", IGDB: 1027, RA: 5371, Hash: "save"},
		romm.ROM{ID: 235, Platform: 10, File: "Adventure (Rev 1).gbc", IGDB: 1027},
		romm.ROM{ID: 236, Platform: 10, File: "Other.gbc", Hash: "save"},
		romm.ROM{ID: 837, Platform: 8, File: "Midori.gb", IGDB: 8377, RA: 5214},
		romm.ROM{ID: 838, Platform: 8, File: "Verified.gb", IGDB: 99001, RA: 5214},
		romm.ROM{ID: 839, Platform: 8, File: "Verified.gb", IGDB: 99001, RA: 99002},
		romm.ROM{ID: 840, Platform: 8, File: "Other.gb", RA: 5214},
		romm.ROM{ID: 841, Platform: 11, File: "Switch Game (v1.0)", IGDB: 99003},
		romm.ROM{ID: 842, Platform: 5, File: "Wrong.ngp", IGDB: 91012},
	)
	for i := range 4 {
		titles = append(titles, romm.ROM{ID: 900 + i, Platform: 9, Name: "Box", IGDB: 92000 + i})
		exec("INSERT INTO games(id,title,igdb_platform_ids) VALUES(?,'Box','[167]')", 92000+i)
	}
	exec("INSERT INTO games(id,title,igdb_platform_ids) VALUES(1027,'Adventure','[22]'),(99001,'Verified','[33]'),(99003,'Switch','[130]')")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected write %s", r.Method)
			w.WriteHeader(405)
			return
		}
		switch r.URL.Path {
		case "/api/users/me":
			fmt.Fprint(w, `{"id":7}`)
		case "/api/platforms":
			_ = json.NewEncoder(w).Encode(systems)
		case "/api/roms":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": titles, "total": len(titles), "offset": 0})
		case "/api/collections":
			fmt.Fprint(w, `[{"id":9,"user_id":7,"name":"Old physical","rom_ids":[900,901,902,903]}]`)
		case "/api/play-sessions":
			fmt.Fprint(w, `[{"id":1,"user_id":7,"rom_id":2,"start_time":"2026-01-01T10:00:00","end_time":"2026-01-01T10:01:00","duration_ms":46725,"updated_at":"2026-01-01T10:01:00"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.RomMURL = srv.URL
	app := newTestEchoPool(t, testDB, cfg)
	user, _ := setupUserGamesUser(t, testDB, app, "romm-e1")
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/token" {
			fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, uuid.NewString())
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer catalog.Close()
	cfg.IGDBClientID, cfg.IGDBClientSecret = uuid.NewString(), uuid.NewString()
	client := igdb.NewClientWithTokenURL(cfg, catalog.URL+"/oauth2/token", ratelimit.NewLocal(100, 100))
	client.SetAPIURLForTest(catalog.URL)
	svc := retro.Service{DB: testDB, Base: srv.URL, Cipher: testEncrypter, Catalog: client}
	if err := svc.Connect(ctx, user, "rmm_"+uuid.NewString(), 9); err != nil {
		t.Fatal(err)
	}
	ra := uuid.NewString()
	exec(`INSERT INTO retro_connections(id,user_id,provider,base_url,external_account_id,credentials_cipher)
 SELECT ?,user_id,'retroachievements','https://example.invalid',1,credentials_cipher FROM retro_connections WHERE user_id=?`, ra, user)
	exec("INSERT INTO retro_platforms(connection_id,external_id,slug,ra_id) VALUES(?,4,'GB',4)", ra)
	exec(`INSERT INTO retro_titles(connection_id,external_id,platform_id,title,ra_id,variant_data)
 VALUES(?,5214,4,'Midori [Subset - Challenge]',5214,'{"parent_game_id":7}'),(?,99002,4,'Main',99002,'{}'),(?,7212,4,'Excluded',7212,'{}')`, ra, ra, ra)
	exec("INSERT INTO retro_ra_progress(connection_id,external_id,total,earned,hardcore,fingerprint) SELECT connection_id,external_id,10,1,1,'{}' FROM retro_titles WHERE connection_id=?", ra)
	exec("INSERT INTO retro_links(connection_id,external_id,match_state,match_method,decided_at) VALUES(?,7212,'pending','excluded',now())", ra)
	syncLibrary := func() {
		t.Helper()
		if err := svc.Sync(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	syncLibrary()
	count(69, "retro_titles t JOIN retro_platforms p ON p.connection_id=t.connection_id AND p.external_id=t.platform_id WHERE t.external_id BETWEEN 1000 AND 1068 AND p.platform IS NOT NULL")
	count(33, "retro_links WHERE external_id BETWEEN 1000 AND 1068 AND match_state='matched'")
	count(36, "retro_links WHERE external_id BETWEEN 1000 AND 1068 AND match_state='pending'")
	count(1, "retro_links WHERE external_id=842 AND match_state='conflict'")
	count(1, "retro_links WHERE external_id=841 AND match_state='matched'")
	count(4, "user_game_platforms WHERE storefront='physical'")
	var physical string
	if err := testDB.NewRaw("SELECT user_game_platform_id FROM retro_links WHERE external_id=900").Scan(ctx, &physical); err != nil {
		t.Fatal(err)
	}
	// Simulate the legacy association and repeat import after an explicit correction.
	exec(`UPDATE retro_links l SET match_state='matched',match_method='igdb',igdb_id=1027,user_game_platform_id=s.user_game_platform_id FROM retro_links s WHERE s.external_id=2 AND l.external_id=234`)
	var target string
	if err := testDB.NewRaw("SELECT user_game_platform_id FROM retro_links WHERE external_id=2").Scan(ctx, &target); err != nil {
		t.Fatal(err)
	}
	for _, d := range []retro.Decision{{Provider: "romm", ExternalID: 235, Copy: target}, {Provider: "romm", ExternalID: 900, Exclude: true}} {
		if err := retro.Decide(ctx, testDB, user, d); err != nil {
			t.Fatal(err)
		}
	}
	syncLibrary()
	syncLibrary()
	count(1, "retro_links WHERE external_id=234 AND match_method='ancillary' AND user_game_platform_id IS NULL")
	count(1, "retro_titles WHERE external_id=234 AND ra_hash='save' AND igdb_id=1027")
	count(1, "retro_links WHERE external_id=236 AND match_state='pending'")
	count(1, "retro_links WHERE external_id=235 AND match_method='manual' AND user_game_platform_id=?", target)
	count(1, "retro_links WHERE external_id=837 AND match_method='igdb_unavailable'")
	count(1, "retro_links WHERE external_id=840 AND match_state='pending'")
	count(1, "retro_links WHERE external_id=5214 AND match_method='subset' AND user_game_platform_id IS NULL")
	count(1, "retro_links WHERE external_id=99002 AND match_state='matched'")
	count(2, "retro_links WHERE external_id IN (7212,900) AND match_method='excluded' AND decided_at IS NOT NULL")
	count(3, "retro_links WHERE external_id BETWEEN 900 AND 903 AND match_state='matched'")
	count(4, "user_game_platforms WHERE storefront='physical'")
	count(4, "retro_collection_memberships")
	// Replaying the additive catalogue seed must preserve the upgraded library.
	for _, name := range []string{"20261029000014_retro_platforms.down.sql", "20261029000014_retro_platforms.up.sql"} {
		script, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = testDB.ExecContext(ctx, string(script)); err != nil {
			t.Fatal(err)
		}
	}
	count(9, "platforms WHERE igdb_platform_id IN (64,35,32,30,78,58,80,119,120)")
	count(1, "retro_connections WHERE provider='romm' AND credentials_cipher LIKE 'enc:v1:%'")
	count(1, "retro_links WHERE external_id=7212 AND match_method='excluded' AND decided_at IS NOT NULL")
	count(1, "retro_events WHERE duration_ms=46725")
	count(40, "user_game_platforms")
	if err := retro.Decide(ctx, testDB, user, retro.Decision{Provider: "romm", ExternalID: 234, Copy: target}); !errors.Is(err, retro.ErrAssociation) {
		t.Fatalf("sidecar accepted: %v", err)
	}
	if err := retro.Decide(ctx, testDB, user, retro.Decision{Provider: "romm", ExternalID: 900, Copy: physical}); err != nil {
		t.Fatal(err)
	}
	// Older RA responses may have only the explicit subset marker.
	exec("UPDATE retro_titles SET variant_data='{}' WHERE connection_id=? AND external_id=5214", ra)
	syncLibrary()
	count(1, "retro_links WHERE external_id=900 AND match_method='manual' AND user_game_platform_id=?", physical)
	count(1, "retro_links WHERE external_id=5214 AND match_method='subset' AND user_game_platform_id IS NULL")
	count(40, "user_game_platforms")
}
