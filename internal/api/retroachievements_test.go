package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/ratelimit"
	"github.com/drzero42/nexorious/internal/services/retro"
	ra "github.com/drzero42/nexorious/internal/services/retroachievements"
	"github.com/drzero42/nexorious/internal/worker/tasks"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type raFixture struct {
	key                       string
	limited, broken, upgraded bool
	details                   int
}

func (f *raFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.UserAgent() != "RK-Gaming-Manager/test" {
		return nil, errors.New("missing versioned RK user agent")
	}
	q := req.URL.Query()
	if q.Get("y") != f.key {
		return nil, errors.New("authentication")
	}
	res := &http.Response{StatusCode: 200, Header: make(http.Header)}
	var body string
	switch req.URL.Path {
	case "/API/API_GetUserProfile.php":
		body = `{"ID":22,"ULID":"PLAYER22","User":"Alice","TotalPoints":190,"TotalSoftcorePoints":31}`
		if q.Get("u") == "Bob" {
			body = `{"ID":23,"ULID":"PLAYER23","User":"Bob"}`
		}
	case "/API/API_GetUserCompletionProgress.php":
		body = fmt.Sprintf(`{"Count":1,"Total":1,"Results":[{"GameID":7,"ConsoleID":3,"MaxPossible":3,"NumAwarded":2,"NumAwardedHardcore":%d,"MostRecentAwardedDate":"2026-01-03T11:00:00Z"}]}`, f.hardCount())
	case "/API/API_GetUserRecentlyPlayedGames.php":
		body = `[{"GameID":7,"ConsoleID":3,"LastPlayed":"2026-01-03 12:45:00"},{"GameID":8,"ConsoleID":4,"LastPlayed":"2026-02-01 01:02:03"}]`
	case "/API/API_GetGameHashes.php":
		if q.Get("i") != "7" {
			return nil, errors.New("unexpected hash lookup")
		}
		body = `{"Results":[{"MD5":"aBc"}]}`
	case "/API/API_GetGameInfoAndUserProgress.php":
		if q.Get("a") != "1" || q.Get("u") != "PLAYER22" {
			return nil, errors.New("wrong query")
		}
		if q.Get("g") == "8" {
			if f.limited {
				res.StatusCode = 429
				res.Header.Set("Retry-After", "120")
				break
			}
			body = `{"ID":8,"ParentGameID":7,"ConsoleID":4,"Title":"No set","ConsoleName":"Other","NumAchievements":0,"NumAwardedToUser":0,"NumAwardedToUserHardcore":0,"Achievements":{}}`
			break
		}
		f.details++
		extra := `,"UserTotalPlaytime":3750,"HighestAwardKind":"beaten-softcore"`
		upgrade := ""
		if f.upgraded {
			extra = `,"UserTotalPlaytime":null,"HighestAwardKind":"beaten-hardcore","HighestAwardDate":"2026-02-05T05:00:00+01:00"`
			upgrade = `,"DateEarnedHardcore":"2026-02-05 04:00:00"`
		}
		body = fmt.Sprintf(`{"ID":7,"Title":"Game","ImageIcon":"/Images/068578.png","ConsoleID":3,"ConsoleName":"SNES","NumAchievements":3,"NumAwardedToUser":2,"NumAwardedToUserHardcore":%d,
 "UserCompletion":"66.67%%","UserCompletionHardcore":"%s"%s,"Achievements":{
 "101":{"ID":101,"Title":"First","BadgeName":"001234","Points":10,"DateEarned":"2025-01-02 00:01:02"%s},
 "102":{"ID":102,"Title":"Second","BadgeName":"001235","Points":15,"DateEarned":"2026-01-03 11:00:00","DateEarnedHardcore":"2026-01-03 11:00:00"},
 "103":{"ID":103,"Title":"Locked","BadgeName":"001236","Points":5}}}`, f.hardCount(), map[int]string{1: "33.33%", 2: "66.67%"}[f.hardCount()], extra, upgrade)
		if f.broken {
			body = `{"ID":7}`
		}
	default:
		return nil, errors.New("unexpected endpoint")
	}
	res.Body = io.NopCloser(strings.NewReader(body))
	return res, nil
}

func (f *raFixture) hardCount() int {
	if f.upgraded {
		return 2
	}
	return 1
}

func TestRetroAchievementsSync(t *testing.T) {
	truncateAllTables(t)
	ctx := t.Context()
	app := newTestEchoPool(t, testDB, testCfg())
	user, session := setupUserGamesUser(t, testDB, app, "ra-owner")
	other, second := setupUserGamesUser(t, testDB, app, "ra-other")
	fixture := &raFixture{key: uuid.NewString(), limited: true}
	svc := retro.Achievements{DB: testDB, Cipher: testEncrypter, Client: ra.New(ratelimit.NewLocal(1000, 100), fixture, "test")}
	if err := svc.Connect(ctx, user, "Alice", fixture.key); err != nil {
		t.Fatal(err)
	}
	if err := svc.Connect(ctx, user, "Bob", fixture.key); !errors.Is(err, retro.ErrChanged) {
		t.Fatal("identity replacement", err)
	}
	const path = "/api/sync/retroachievements/"
	if rec := postAuth(t, app, path+"connect", second, "{}"); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	if rec := postAuth(t, app, path+"sync", second, "{}"); rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	first := postAuth(t, app, path+"sync", session, "{}")
	repeat := postAuth(t, app, path+"sync", session, "{}")
	if first.Code != 202 || repeat.Code != 202 || first.Body.String() != repeat.Body.String() {
		t.Fatal("queue deduplication")
	}
	count := func(want int, from string, args ...any) {
		t.Helper()
		var n int
		if err := testDB.NewRaw("SELECT count(*) FROM "+from, args...).Scan(ctx, &n); err != nil || n != want {
			t.Fatalf("%s got %d want %d: %v", from, n, want, err)
		}
	}
	count(1, "retro_connections WHERE credentials_cipher LIKE 'enc:v1:%' AND user_id=?", user)
	worker := tasks.AchievementsWorker{Service: svc}
	job := &river.Job[tasks.AchievementsArgs]{JobRow: &rivertype.JobRow{ID: 82002}, Args: tasks.AchievementsArgs{UserID: user}}
	var snooze *rivertype.JobSnoozeError
	if err := worker.Work(ctx, job); !errors.As(err, &snooze) || snooze.Duration != 120*time.Second {
		t.Fatal("quota ignored")
	}
	count(1, "jobs WHERE id='ra-82002' AND status='pending'")
	count(1, "retro_ra_progress WHERE earned=2 AND hardcore=1 AND softcore_only=1 AND playtime_seconds=3750")
	count(1, "retro_connections WHERE last_success_at IS NULL")
	job.Metadata = []byte(`{"snoozes":3}`)
	if err := worker.Work(ctx, job); err == nil || errors.As(err, &snooze) {
		t.Fatal("unbounded retry")
	}
	job.Metadata = nil
	fixture.limited = false
	if err := worker.Work(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if fixture.details != 1 {
		t.Fatal("repeated details", fixture.details)
	}
	count(2, "retro_titles")
	count(1, "retro_titles WHERE external_id=7 AND variant_data->>'image_icon'='/Images/068578.png'")
	const badges = "/api/sync/romm/overview?view=achievements&id=7"
	if r := getAuth(t, app, badges, session); r.Code != 200 || !strings.Contains(r.Body.String(), "001234") || !strings.Contains(r.Body.String(), "001236") {
		t.Fatalf("missing badge references: %d %s", r.Code, r.Body.String())
	}
	if r := getAuth(t, app, badges, second); r.Code != 200 || strings.TrimSpace(r.Body.String()) != "[]" {
		t.Fatal("badges visible to another user", r.Code)
	}
	count(1, "retro_titles WHERE external_id=8 AND variant_data->>'parent_game_id'='7'")
	count(1, "retro_ra_progress WHERE external_id=8 AND playtime_seconds IS NULL AND total=0")
	count(1, "retro_connections WHERE hardcore_points=190 AND softcore_points=31 AND last_success_at IS NOT NULL")
	count(1, "retro_ra_progress WHERE external_id=7 AND last_played='2026-01-03T12:45:00Z' AND completion='66.67%'")
	count(0, "user_games")
	count(0, "retro_ra_candidates")
	count(2, "retro_ra_events WHERE achievement_id IS NOT NULL")
	fixture.upgraded = true
	fixture.broken = true
	if err := svc.Sync(ctx, user); !errors.Is(err, ra.ErrPartial) {
		t.Fatal("partial data", err)
	}
	count(1, "retro_ra_progress WHERE hardcore=1")
	fixture.broken = false
	if err := svc.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	count(1, "retro_ra_progress WHERE earned=2 AND hardcore=2 AND softcore_only=0 AND playtime_seconds=3750")
	count(3, "retro_achievements WHERE active")
	count(1, "(SELECT sum(points) AS earned FROM retro_achievements WHERE earned_at IS NOT NULL OR hardcore_at IS NOT NULL) totals WHERE earned=25")
	count(1, "retro_achievements WHERE achievement_id=101 AND points=10 AND earned_at<hardcore_at")
	count(1, "retro_achievements WHERE achievement_id=103 AND earned_at IS NULL AND hardcore_at IS NULL")
	count(3, "retro_ra_events WHERE achievement_id IS NOT NULL")
	count(1, "retro_ra_events WHERE kind='beaten-hardcore' AND occurred_at='2026-02-05T04:00:00Z'")

	// Add an owned RomM source after RA, including a variant with only a hash.
	id := uuid.NewString()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(query, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO retro_connections(id,user_id,provider,base_url,external_account_id,credentials_cipher)
 SELECT ?,user_id,'romm','https://example.invalid',1,credentials_cipher FROM retro_connections WHERE user_id=?`, id, user)
	exec("INSERT INTO retro_platforms(connection_id,external_id,slug,ra_id) VALUES(?,9,'snes',3)", id)
	exec(`INSERT INTO retro_titles(connection_id,external_id,platform_id,title,igdb_id,ra_id,ra_hash,variant_data)
 VALUES(?,10,9,'A',55,7,NULL,'{}'),(?,11,9,'B',55,NULL,'ABC','{}'),(?,12,9,'C',56,9,'abc','{}')`, id, id, id)
	if err := svc.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	count(1, "retro_ra_candidates WHERE evidence='ra_id' AND NOT conflict")
	count(1, "retro_ra_candidates WHERE evidence='ra_hash' AND NOT conflict")
	count(1, "retro_ra_candidates WHERE conflict")
	if err := svc.Connect(ctx, other, "Alice", fixture.key); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(ctx, other); err != nil {
		t.Fatal(err)
	}
	count(0, "retro_ra_candidates WHERE user_id=?", other)
	count(6, "retro_achievements")
	// Stress the 25+1 pagination with archived badge references.
	exec(`INSERT INTO retro_achievements(connection_id,external_id,achievement_id,title,description,badge,points)
 SELECT c.id,7,n,'Badge','',n::text,1 FROM retro_connections c CROSS JOIN generate_series(10000,12539) n
 WHERE c.user_id=? AND c.provider='retroachievements'`, user)
	seen := map[int]bool{}
	for offset := 0; offset < 2543; offset += 25 {
		r := getAuth(t, app, fmt.Sprintf("%s&offset=%d", badges, offset), session)
		var rows []struct {
			ID    int    `json:"achievement_id"`
			Badge string `json:"badge"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &rows); err != nil || len(rows) != min(26, 2543-offset) {
			t.Fatalf("offset %d: %v count %d", offset, err, len(rows))
		}
		for _, row := range rows[:min(25, len(rows))] {
			if row.Badge == "" || row.ID >= 10000 && row.Badge != fmt.Sprint(row.ID) {
				t.Fatal("lost badge", row.ID)
			}
			seen[row.ID] = true
		}
	}
	if len(seen) != 2543 {
		t.Fatal("incomplete badge pagination", len(seen))
	}
	if r := getAuth(t, app, badges+"&offset=25", second); r.Code != 200 || strings.TrimSpace(r.Body.String()) != "[]" {
		t.Fatal("cross-account badge page")
	}
	count(0, "user_games")
	count(0, "progress_observations")
}
