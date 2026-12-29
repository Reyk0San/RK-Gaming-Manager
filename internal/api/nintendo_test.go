package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/drzero42/nexorious/internal/services/igdb"
	n "github.com/drzero42/nexorious/internal/services/nintendoimport"
)

const nPath = "/api/sync/nintendo/"

func nFile(t *testing.T, name string) string {
	t.Helper()
	files, _ := filepath.Glob("../services/nintendoimport/testdata/" + name + "*")
	if len(files) != 1 {
		t.Fatal(name)
	}
	b, e := os.ReadFile(files[0])
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func nRequest(t *testing.T, name string, choices map[string]n.Choice) string {
	t.Helper()
	r := n.Request{Choices: choices}
	if name == "csv" {
		r.Games = nFile(t, "games")
		r.Daily = nFile(t, "daily")
	} else {
		r.Document = json.RawMessage(nFile(t, name))
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func nResult(t *testing.T, r *httptest.ResponseRecorder) n.Result {
	t.Helper()
	var out n.Result
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
		t.Fatalf("%d %.500s", r.Code, r.Body.String())
	}
	return out
}
func nCount(t *testing.T, q string, want int) {
	t.Helper()
	var count int
	if err := testDB.NewRaw(q).Scan(t.Context(), &count); err != nil || count != want {
		t.Fatalf("%s got %d want %d err=%v", q, count, want, err)
	}
}

func TestNintendoHistory(t *testing.T) {
	truncateAllTables(t)
	app := newTestEcho(t, testDB, testCfg())
	_, u := setupUserGamesUser(t, testDB, app, "nim-owner")
	_, other := setupUserGamesUser(t, testDB, app, "nim-other")
	post := func(path, name string, choices map[string]n.Choice) n.Result {
		t.Helper()
		return nResult(t, postAuth(t, app, nPath+path, u, nRequest(t, name, choices)))
	}
	if getAuth(t, app, nPath+"activities", "").Code != 401 {
		t.Fatal("unprotected")
	}
	if v := post("preview", "csv", nil); v.Counts["new"] != 16 || v.Counts["excluded"] != 3 {
		t.Fatal(v.Counts)
	}
	nCount(t, "SELECT count(*) FROM nintendo_activities", 0)
	post("confirm", "csv", nil)
	if v := post("confirm", "qualification", nil); v.Counts["unchanged"] != 16 {
		t.Fatal(v.Counts)
	}
	nCount(t, "SELECT count(*) FROM nintendo_observations WHERE from_json AND from_csv", 16)
	nCount(t, "SELECT count(*) FROM user_games", 0)
	for _, x := range []struct{ name, outcome string }{{"NIM-05", "updated"}, {"NIM-04", "updated"}, {"NIM-16", "stale"}, {"NIM-05", "unchanged"}} {
		if v := post("confirm", x.name, nil); v.Counts[x.outcome] != 1 {
			t.Fatal(x, v.Counts)
		}
	}
	nCount(t, "SELECT count(*) FROM nintendo_observations WHERE state='active'", 16)
	nCount(t, "SELECT count(*) FROM nintendo_observations WHERE state='superseded'", 2)
	nCount(t, "SELECT count(*) FROM nintendo_observations WHERE state='stale'", 1)
	yes := true
	choices := map[string]n.Choice{"nim15-systeme": {Include: &yes}}
	post("confirm", "NIM-11", choices)
	post("confirm", "NIM-15", choices)
	if r := getAuth(t, app, nPath+"activities", other); strings.TrimSpace(r.Body.String()) != "[]" {
		t.Fatal(r.Body.String())
	}
	nResult(t, postAuth(t, app, nPath+"confirm", other, nRequest(t, "NIM-15", choices)))
	nCount(t, "SELECT count(*) FROM nintendo_activities WHERE activity_key='nim15-systeme'", 3)
	post("confirm", "NIM-06", map[string]n.Choice{"nim06-absente": {Include: &yes}, "nim06-null": {Include: &yes}, "nim06-zero": {Include: &yes}})
	nCount(t, "SELECT count(DISTINCT payload->'duration'->>'presence') FROM nintendo_observations", 3)
	post("confirm", "NIM-14", nil)
	nCount(t, "SELECT count(*) FROM nintendo_activities WHERE igdb_id IS NOT NULL", 0)
	nCount(t, "SELECT count(*) FROM user_games", 0)
}

func TestNintendoConcurrent(t *testing.T) {
	truncateAllTables(t)
	app := newTestEcho(t, testDB, testCfg())
	user, _ := setupUserGamesUser(t, testDB, app, "nim-race")
	service := n.Service{DB: testDB}
	req := n.Request{Document: json.RawMessage(nFile(t, "qualification"))}
	var wg sync.WaitGroup
	start := make(chan struct{})
	outcomes := make(chan n.Result, 2)
	for range 2 {
		wg.Go(func() {
			<-start
			res, err := service.Import(t.Context(), user, req, true)
			if err != nil {
				t.Error(err)
			}
			outcomes <- res
		})
	}
	close(start)
	wg.Wait()
	a, b := <-outcomes, <-outcomes
	if a.Counts["new"]+b.Counts["new"] != 16 || a.Counts["unchanged"]+b.Counts["unchanged"] != 16 {
		t.Fatal(a.Counts, b.Counts)
	}
	nCount(t, "SELECT count(*) FROM nintendo_observations", 16)
}

func TestNintendoLibrary(t *testing.T) {
	truncateAllTables(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth2/token" {
			fmt.Fprint(w, `{"access_token":"fake","expires_in":3600}`)
			return
		}
		fmt.Fprint(w, `[{"id":15698,"name":"Metroid Dread","platforms":[{"id":130,"name":"Switch"}]}]`)
	}))
	defer srv.Close()
	app := newTestEchoWithLiveIGDB(t, testDB, srv.URL)
	_, u := setupUserGamesUser(t, testDB, app, "nim-link")
	choice := n.Choice{IGDB: 15698, Storefront: "physical"}
	post := func(name string, choices map[string]n.Choice) n.Result {
		t.Helper()
		return nResult(t, postAuth(t, app, nPath+"confirm", u, nRequest(t, name, choices)))
	}
	if r := postAuth(t, app, nPath+"confirm", u, nRequest(t, "qualification", map[string]n.Choice{"hyrule-warriors": choice})); r.Code != 400 {
		t.Fatalf("incompatible: %d %s", r.Code, r.Body)
	}
	result := post("qualification", map[string]n.Choice{"metroid": choice})
	item := result.Items[2]
	if item.Effective != nil || item.PlatformID == "" {
		t.Fatal(item)
	}
	var ug string
	if err := testDB.NewRaw("SELECT user_game_id FROM user_game_platforms WHERE id=?", item.PlatformID).Scan(t.Context(), &ug); err != nil {
		t.Fatal(err)
	}
	manual := func(body string) {
		t.Helper()
		r := putAuth(t, app, "/api/user-games/"+ug+"/platforms/"+item.PlatformID, u, body)
		if r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
	}
	manual(`{"hours_played":2}`)
	if v := post("NIM-05", nil).Items[0]; v.Effective == nil || *v.Effective != 2 {
		t.Fatal(v)
	}
	manual(`{"hours_played":0}`)
	if v := post("NIM-04", nil).Items[0]; v.Effective == nil || *v.Effective != 0 {
		t.Fatal(v)
	}
	manual(`{"clear_hours_override":true}`)
	if v := post("NIM-16", nil).Items[0]; v.Effective == nil || *v.Effective != 8 {
		t.Fatal(v)
	}
	// A later failure must roll back earlier inserts in the same request.
	duplicate := strings.Replace(nRequest(t, "qualification", map[string]n.Choice{"metroid": choice}), "nintendo-qualif", "other-profile", 1)
	if r := postAuth(t, app, nPath+"confirm", u, duplicate); r.Code != 409 {
		t.Fatal(r.Code, r.Body)
	}
	nCount(t, "SELECT count(*) FROM nintendo_activities WHERE profile_key='other-profile'", 0)
	nCount(t, "SELECT count(*) FROM user_games", 1)
	nRoundTrip(t)
}

func nRoundTrip(t *testing.T) {
	ctx := context.Background()
	tx, err := testDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, suffix := range []string{"10_nintendo_library.down", "09_nintendo_match.down", "08_nintendo_activity.down", "08_nintendo_activity.up", "09_nintendo_match.up", "10_nintendo_library.up"} {
		b, err := migrations.FS.ReadFile("202610290000" + suffix + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.ExecContext(ctx, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = tx.NewRaw("SELECT count(*) FROM user_game_platforms WHERE hours_played IS NULL").Scan(ctx, &count); err != nil || count != 1 {
		t.Fatal(err, count)
	}
}

func TestNintendoContinuity(t *testing.T) {
	truncateAllTables(t)
	app := newTestEcho(t, testDB, testCfg())
	user, _ := setupUserGamesUser(t, testDB, app, "nim-continuity")
	svc := n.Service{DB: testDB, Catalog: nCatalog{}}
	for i, platform := range []string{"Nintendo Switch", "Nintendo Switch 2"} {
		doc := fmt.Sprintf(`{"schema_version":"nintendo.activity.v1","profile_key":"p%d","activities":[{"activity_key":"totk","title":"TOTK","software_type":"game","reported_platform":"%s","continuity_group_key":"zelda-totk","cumulative":{"duration":{"minutes":12600,"precision":"exact"}}}]}`, i, platform)
		req := n.Request{Document: json.RawMessage(doc), Choices: map[string]n.Choice{"totk": {IGDB: 119388 + i, Storefront: "physical"}}}
		res, err := svc.Import(t.Context(), user, req, true)
		if err != nil {
			t.Fatal(err)
		}
		if res.Items[0].Blocked != "continuity" || res.Items[0].Effective != nil {
			t.Fatal(res)
		}
		req.Document = json.RawMessage(strings.Replace(doc, "12600", "12000", 1))
		if v, err := svc.Import(t.Context(), user, req, true); err != nil || v.Counts["conflict"] != 1 {
			t.Fatal(err, v)
		}
	}
	nCount(t, "SELECT count(*) FROM user_game_platforms WHERE hours_played IS NULL", 2)
	nCount(t, "SELECT count(*) FROM nintendo_observations WHERE state='active'", 2)
	candidates, err := svc.Candidates(t.Context(), "nintendo-switch", "DOOM")
	if err != nil || len(candidates) != 2 {
		t.Fatal(err, candidates)
	}
}

type nCatalog struct{}

func (nCatalog) GetGameByID(_ context.Context, id int) (*igdb.GameMetadata, error) {
	return &igdb.GameMetadata{IgdbID: id, Title: "TOTK", PlatformIDs: []int{130, 508}}, nil
}
func (nCatalog) SearchGames(context.Context, string, int, []int) ([]igdb.GameMetadata, error) {
	return []igdb.GameMetadata{{IgdbID: 1, Title: "DOOM", PlatformIDs: []int{130}}, {IgdbID: 2, Title: "DOOM", PlatformIDs: []int{130}}, {IgdbID: 3, Title: "DOOM", PlatformIDs: []int{41}}}, nil
}
