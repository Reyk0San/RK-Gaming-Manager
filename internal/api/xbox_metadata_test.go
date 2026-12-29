package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/drzero42/nexorious/internal/services/igdb"
	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

func TestXboxCatalogEnrichment(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	var groundedRequests, wolfRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth2/token":
			_, _ = io.WriteString(w, `{"access_token":"xbox-test-token","expires_in":3600}`)
		case "/games":
			raw, _ := io.ReadAll(r.Body)
			switch {
			case strings.Contains(string(raw), "id = 125624;"):
				switch groundedRequests.Add(1) {
				case 1:
					w.WriteHeader(503)
					return
				case 2:
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(429)
					return
				}
				_, _ = io.WriteString(w, `[{"id":125624,"name":"Grounded","slug":"grounded","summary":"Backyard adventure",
					"first_release_date":1664236800,"cover":{"image_id":"co_f22_grounded"},"genres":[{"name":"Adventure"}],
					"involved_companies":[{"developer":true,"company":{"name":"Developer"}},{"publisher":true,"company":{"name":"Publisher"}}],
					"platforms":[{"id":169,"name":"Xbox Series X|S"},{"id":49,"name":"Xbox One"}],"total_rating":82.1,"total_rating_count":13,
					"game_modes":[{"name":"Cooperative"}],"themes":[{"name":"Survival"}],"player_perspectives":[{"name":"First person"}]}]`)
			case strings.Contains(string(raw), "id = 2031;"):
				if wolfRequests.Add(1) == 1 {
					_, _ = io.WriteString(w, `[{"id":2031,"name":"Wolfenstein: The New Order","first_release_date":1400544000,
						"cover":{"image_id":"co_f22_wolf"},"platforms":[{"id":49,"name":"Xbox One"}],"game_type":{"type":"Main Game"}}]`)
					return
				}
				// A later partial response must not erase the release date,
				// cover or platforms stored during confirmation.
				_, _ = io.WriteString(w, `[{"id":2031,"name":"Wolfenstein: The New Order","slug":"wolfenstein-the-new-order","summary":"Campaign","themes":[{"name":" "},{"name":""}]}]`)
			case strings.Contains(string(raw), "id = 4501;"):
				_, _ = io.WriteString(w, `[{"id":4501,"name":"New Catalog Game","summary":"New description","slug":"new-catalog-game","platforms":[{"id":49,"name":"Xbox One"}]}]`)
			default:
				t.Errorf("unexpected IGDB game query %q", raw)
				w.WriteHeader(404)
			}
		case "/game_time_to_beats":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "125624") {
				_, _ = io.WriteString(w, `[{"hastily":36000,"normally":72000,"completely":144000}]`)
				return
			}
			w.WriteHeader(503)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	cfg := testCfg()
	cfg.IGDBClientID, cfg.IGDBClientSecret, cfg.IGDBMaxRetries = "fixture", "fixture", 1
	client := igdb.NewClientWithTokenURL(cfg, srv.URL+"/oauth2/token", ratelimit.NewLocal(100, 100))
	client.SetAPIURLForTest(srv.URL)
	app := newTestEchoConfiguredIGDB(t, testDB, cfg, client)
	user, token := setupUserGamesUser(t, testDB, app, "xbox-enrichment")
	other, otherToken := setupUserGamesUser(t, testDB, app, "xbox-enrichment-other")
	account, epoch := uuid.NewString(), uuid.NewString()
	otherAccount, otherEpoch := uuid.NewString(), uuid.NewString()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(q, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES (?,?,'42'),(?,?,'42')`, account, user, otherAccount, other)
	exec(`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile)
		VALUES (?,?,?,1,'fixture-only','{}'),(?,?,?,1,'fixture-only','{}')`, user, account, epoch, other, otherAccount, otherEpoch)
	exec(`INSERT INTO games(id,title,igdb_platform_ids,last_updated,description,igdb_slug,cover_art_url) VALUES
		(125624,'Grounded','[49,169]',now()-interval '2 days',NULL,NULL,NULL),
		(116200,'Back 4 Blood','169,48,6,167,49',now()-interval '1 day','Complete metadata','back-4-blood','/static/cover_art/back.jpg')`)
	exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id) VALUES
		('grounded',?,'microsoft-store','2105342780','Grounded',125624),('wolf',?,'microsoft-store','1677025209','Wolfenstein: The New Order',NULL),
		('new',?,'microsoft-store','4501','New Catalog Game',NULL),('back',?,'microsoft-store','210179407','Back 4 Blood',116200),
		('other-grounded',?,'microsoft-store','2105342780','Grounded',125624)`, user, user, user, user, other)
	exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,platforms,category,match_level,manual_igdb_id,
			seconds,earned,possible,score,max_score,playtime_at,achievements_at,candidates)
		VALUES (?,'2105342780','grounded',ARRAY['xbox-series'],'game','manual',125624,219240,1,45,50,3300,now(),now(),'[{"id":125624}]'),
		(?,'2105342780','other-grounded',ARRAY['xbox-series'],'game','manual',125624,NULL,NULL,NULL,NULL,NULL,NULL,NULL,'[]'),
		(?,'210179407','back',ARRAY['xbox-one'],'game','manual',116200,NULL,NULL,NULL,NULL,NULL,NULL,NULL,'[]'),
		(?,'1677025209','wolf',ARRAY['xbox-one'],'game','none',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,'[]'),
		(?,'4501','new',ARRAY['xbox-one'],'game','probable',NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,'[{"id":4501,"name":"New Catalog Game","platform_ids":[49]}]')`, account, otherAccount, account, account, account)
	exec(`UPDATE xbox_titles SET match_key=jsonb_build_array('New Catalog Game','game',ARRAY['xbox-one'], false,NULL,NULL)::text WHERE external_game_id='new'`)
	exec(`INSERT INTO user_games (id,user_id,game_id,play_status,personal_notes) VALUES
		('grounded-library',?,125624,'in_progress','keep this'),('back-library',?,116200,'in_progress','keep this')`, user, user)
	exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,ownership_status,hours_played,external_game_id,sync_from_source) VALUES
		('grounded-platform','grounded-library','xbox-series','microsoft-store','subscription',0,'grounded',true),
		('back-platform','back-library','xbox-one','microsoft-store','owned',0,NULL,false)`)
	exec(`INSERT INTO progress_manual_overrides(user_game_platform_id,hours_played) VALUES('grounded-platform',0)`)
	exec(`INSERT INTO progress_observations(user_game_platform_id,hours_played,source_account_id,observed_at) VALUES('grounded-platform',60.9,?,now())`, account)

	const base = "/api/sync/xbox/titles/"
	check := func(rec *httptest.ResponseRecorder, status int) {
		t.Helper()
		if rec.Code != status {
			t.Fatalf("want %d: got %d %s", status, rec.Code, rec.Body)
		}
	}
	check(postAuth(t, app, base+"1677025209/metadata", otherToken, fmt.Sprintf(`{"epoch":%q}`, otherEpoch)), 404)
	check(postAuth(t, app, base+"2105342780/metadata", token, fmt.Sprintf(`{"epoch":%q}`, otherEpoch)), 404)
	check(postAuth(t, app, base+"2105342780/metadata", token, fmt.Sprintf(`{"epoch":%q}`, epoch)), 202)
	check(postAuth(t, app, base+"2105342780/metadata", otherToken, fmt.Sprintf(`{"epoch":%q}`, otherEpoch)), 202)
	check(putAuth(t, app, base+"1677025209/match", token, fmt.Sprintf(`{"epoch":%q,"igdb_id":2031,"manual":true}`, epoch)), 204)
	exec(`UPDATE games SET howlongtobeat_main=9,themes='Keep theme' WHERE id=2031`)
	check(putAuth(t, app, base+"4501/match", token, fmt.Sprintf(`{"epoch":%q,"igdb_id":4501}`, epoch)), 204)
	for _, f := range []struct {
		title, platform string
		game            int
	}{
		{"1677025209", "xbox-one", 2031}, {"4501", "xbox-one", 4501}, {"210179407", "xbox-one", 116200}, {"2105342780", "xbox-series", 125624},
	} {
		got := postAuth(t, app, base+f.title+"/import", token, fmt.Sprintf(
			`{"epoch":%q,"igdb_id":%d,"platform":%q,"ownership_status":"owned","sync_from_source":true}`, epoch, f.game, f.platform))
		check(got, 200)
	}
	if groundedRequests.Load() != 0 || wolfRequests.Load() != 1 {
		t.Fatal("import called a provider synchronously")
	}
	var count int
	if err := testDB.NewRaw(`SELECT count(*) FROM river_job WHERE kind='metadata_fetch' AND queue='metadata_refresh'`).Scan(ctx, &count); err != nil || count != 3 {
		t.Fatalf("want three globally deduplicated jobs, got %d: %v", count, err)
	}
	var queuedBack bool
	if err := testDB.NewRaw(`SELECT EXISTS(SELECT 1 FROM river_job WHERE kind='metadata_fetch' AND args->>'game_id'='116200')`).Scan(ctx, &queuedBack); err != nil || queuedBack {
		t.Fatal("complete historical record scheduled for automatic enrichment", err)
	}

	storage := t.TempDir()
	if err := os.Mkdir(filepath.Join(storage, "cover_art"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "cover_art", "co_f22_grounded.jpg"), []byte("cached cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	worker := tasks.MetadataFetchWorker{DB: testDB, IGDBClient: client, StoragePath: storage}
	work := func(id int32, attempt int) error {
		return worker.Work(ctx, &river.Job[tasks.MetadataFetchArgs]{
			JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: 3}, Args: tasks.MetadataFetchArgs{GameID: id},
		})
	}
	if err := work(125624, 1); err == nil {
		t.Fatal("temporary provider error did not request a retry")
	}
	verify := func(q string, args ...any) {
		t.Helper()
		var ok bool
		if err := testDB.NewRaw(q, args...).Scan(ctx, &ok); err != nil || !ok {
			t.Fatal("catalog or collection invariant failed", err, q)
		}
	}
	verify(`SELECT description IS NULL AND last_updated<now()-interval '1 day' FROM games WHERE id=125624`)
	for _, id := range []int32{125624, 2031, 4501} {
		if err := work(id, 2); err != nil {
			t.Fatal(id, err)
		}
	}
	if groundedRequests.Load() != 3 {
		t.Fatal("429 did not retry exactly once", groundedRequests.Load())
	}
	verify(`SELECT description='Backyard adventure' AND developer='Developer' AND publisher='Publisher' AND release_date IS NOT NULL
		AND genre='Adventure' AND rating_average=82.1 AND rating_count=13 AND igdb_slug='grounded'
		AND igdb_platform_ids='[169,49]' AND igdb_platform_names IS NOT NULL AND game_modes='Cooperative' AND themes='Survival'
		AND player_perspectives='First person' AND cover_art_url='/static/cover_art/co_f22_grounded.jpg'
		AND howlongtobeat_main=10 AND howlongtobeat_extra=20 AND howlongtobeat_completionist=40
		AND last_updated>now()-interval '1 minute' FROM games WHERE id=125624`)
	verify(`SELECT description='Campaign' AND igdb_slug='wolfenstein-the-new-order' AND release_date='2014-05-20'
		AND cover_art_url LIKE 'https://%co_f22_wolf.jpg' AND igdb_platform_ids='[49]' AND howlongtobeat_main=9 AND themes='Keep theme' FROM games WHERE id=2031`)
	verify(`SELECT description='New description' AND igdb_slug='new-catalog-game' FROM games WHERE id=4501`)
	verify(`SELECT igdb_platform_ids='169,48,6,167,49' AND cover_art_url='/static/cover_art/back.jpg' FROM games WHERE id=116200`)
	verify(`SELECT p.hours_played=0 AND p.ownership_status='subscription' AND u.personal_notes='keep this' AND u.play_status='in_progress'
		FROM user_game_platforms p JOIN user_games u ON u.id=p.user_game_id WHERE p.id='grounded-platform'`)
	verify(`SELECT manual_igdb_id=125624 AND seconds=219240 AND earned=1 AND possible=45 AND score=50 AND max_score=3300
		FROM xbox_titles WHERE external_game_id='grounded'`)
	verify(`SELECT count(*)=0 FROM user_games WHERE user_id=?`, other)
	got := getAuth(t, app, base+"2105342780", token)
	check(got, 200)
	var title xboxnetwork.TitleView
	var candidates []struct {
		Cover string `json:"cover_art_url"`
	}
	if json.Unmarshal(got.Body.Bytes(), &title) != nil || json.Unmarshal(title.Candidates, &candidates) != nil ||
		title.MetadataNeedsEnrichment || len(candidates) != 1 || candidates[0].Cover != "/static/cover_art/co_f22_grounded.jpg" {
		t.Fatal("cached cover is unavailable in candidate data", got.Body)
	}
	if err := usergame.UpdatePlatform(ctx, testDB, usergame.UpdatePlatformParams{
		UserID: user, UserGameID: "grounded-library", PlatformID: "grounded-platform",
		Fields: usergame.PlatformInput{ClearHoursOverride: true},
	}); err != nil {
		t.Fatal(err)
	}
	verify(`SELECT hours_played=60.9 FROM user_game_platforms WHERE id='grounded-platform'`)
	verify(`SELECT hours_played=60.9 AND source_account_id=? FROM progress_observations WHERE user_game_platform_id='grounded-platform'`, account)
	// River keeps completed unique jobs during its retention window. A retry
	// after success therefore does not start another catalog refresh.
	exec(`UPDATE river_job SET state='completed',finalized_at=now() WHERE kind='metadata_fetch' AND args->>'game_id'='125624'`)
	check(postAuth(t, app, base+"2105342780/metadata", token, fmt.Sprintf(`{"epoch":%q}`, epoch)), 202)
	verify(`SELECT count(*)=1 FROM river_job WHERE kind='metadata_fetch' AND args->>'game_id'='125624'`)
}
