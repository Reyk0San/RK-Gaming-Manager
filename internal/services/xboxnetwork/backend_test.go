package xboxnetwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/config"
	"github.com/drzero42/nexorious/internal/crypto"
	"github.com/drzero42/nexorious/internal/db/migrations"
	"github.com/testcontainers/testcontainers-go"
	pg "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
	migrate "github.com/uptrace/bun/migrate"
)

func TestBackendLifecycle(t *testing.T) {
	ctx := context.Background()
	ctr, err := pg.Run(ctx, "postgres:18-alpine", pg.WithDatabase("rk"), pg.WithUsername("rk"), pg.WithPassword("fixture"), testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2)))
	if err != nil {
		t.Fatal(err)
	}
	defer ctr.Terminate(ctx)
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector(pgdriver.WithDSN(dsn))), pgdialect.New())
	defer db.Close()
	m := migrate.NewMigrator(db, migrations.Migrations)
	if err = m.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := db.NewRaw(q, args...).Exec(ctx); e != nil {
			t.Fatal(e)
		}
	}
	execSQL(`INSERT INTO users(id,username,password_hash) VALUES ('owner','owner','x'),('other','other','x')`)
	execSQL(`INSERT INTO external_games(id,user_id,storefront,external_id,title) VALUES('steam-ref','owner','steam','42','Steam')`)
	execSQL(`INSERT INTO games(id,title,igdb_platform_ids) VALUES(9,'First','[49,169,6]')`)
	execSQL(`INSERT INTO user_games(id,user_id,game_id) VALUES('ug','owner',9)`)
	execSQL(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,hours_played) VALUES('p','ug','xbox-one','microsoft-store',0)`)
	execSQL(`INSERT INTO progress_manual_overrides(user_game_platform_id,hours_played) VALUES('p',0)`)
	for _, name := range []string{"06_xbox_enrichment.down", "05_xbox_diagnostics.down", "04_xbox_network.down", "04_xbox_network.up", "05_xbox_diagnostics.up", "06_xbox_enrichment.up"} {
		raw, e := migrations.FS.ReadFile("202610290000" + name + ".sql")
		if e != nil {
			t.Fatal(e)
		}
		execSQL(string(raw))
	}
	var sentinel string
	if err = db.NewRaw(`SELECT title FROM external_games WHERE id='steam-ref'`).Scan(ctx, &sentinel); err != nil || sentinel != "Steam" {
		t.Fatal("migration lost existing game", err)
	}
	key, _ := crypto.NewEncrypter(strings.Repeat("x", 32))
	b := NewBackend(db, key, &config.Config{XboxClientID: "11111111-1111-4111-8111-111111111111", XboxBatchSize: 20})
	var minutesZero atomic.Bool
	var refreshes atomic.Int32
	var partial, blocked, switchUser, absent, delayConsent, rateLimited, revoked atomic.Bool
	consentStarted, allowConsent := make(chan struct{}), make(chan struct{})
	barrier, release := make(chan struct{}, 1), make(chan struct{})
	b.client = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		var body string
		code := 200
		xuid := "42"
		if switchUser.Load() {
			xuid = "84"
		}
		switch req.URL.Host {
		case "login.microsoftonline.com":
			if strings.HasSuffix(req.URL.Path, "devicecode") {
				body = `{"verification_uri":"https://www.microsoft.com/link","user_code":"TEST-ONLY","device_code":"PRIVATE-device","interval":5,"expires_in":900}`
			} else {
				req.ParseForm()
				n := refreshes.Load()
				if req.Form.Get("grant_type") == "refresh_token" {
					if revoked.Load() {
						code = 400
						body = `{"error":"invalid_grant"}`
						break
					}
					if req.Form.Get("refresh_token") != fmt.Sprintf("PRIVATE-refresh-%d", n) {
						t.Error("stale refresh reused")
					}
					n = refreshes.Add(1)
				}
				body = fmt.Sprintf(`{"access_token":"PRIVATE-access","refresh_token":"PRIVATE-refresh-%d"}`, n)
			}
		case "user.auth.xboxlive.com":
			body = `{"Token":"PRIVATE-user"}`
		case "xsts.auth.xboxlive.com":
			if delayConsent.Load() {
				close(consentStarted)
				<-allowConsent
			}
			body = fmt.Sprintf(`{"Token":"PRIVATE-xsts","DisplayClaims":{"xui":[{"uhs":"100","xid":"%s"}]}}`, xuid)
		case "profile.xboxlive.com":
			body = fmt.Sprintf(`{"profileUsers":[{"id":"%s","settings":[{"id":"Gamertag","value":"Player"},{"id":"Gamerscore","value":"50"}]}]}`, xuid)
		case "titlehub.xboxlive.com":
			if rateLimited.Load() {
				return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"180"}}, Body: io.NopCloser(strings.NewReader("PRIVATE"))}, nil
			}
			if blocked.Load() {
				barrier <- struct{}{}
				<-release
			}
			body = `{"titles":[{"titleId":"99","name":"First","type":"Game","devices":["Scarlett","Durango","Win32"],"detail":{"availabilities":[{"productId":"9ABCDEF12345"}]},"serviceConfigId":"11111111-1111-4111-8111-111111111111"}]}`
		case "achievements.xboxlive.com":
			if strings.HasSuffix(req.URL.Path, "/history/titles") {
				body = `{"titles":[{"titleId":99,"name":"First"},{"titleId":100,"name":"Second"}],"pagingInfo":{"totalRecords":2}}`
			} else if req.URL.Query().Get("titleId") == "100" {
				body = `{"achievements":[],"pagingInfo":{"totalRecords":0}}`
			} else if req.URL.Query().Get("continuationToken") == "" {
				body = `{"achievements":[{"id":"a","serviceConfigId":"11111111-1111-4111-8111-111111111111","titleAssociations":[{"id":99}],"isSecret":true,"progressState":"NotStarted","name":"SPOILER","lockedDescription":"SPOILER","mediaAssets":[{"type":"Icon","url":"https://dlassets-ssl.xboxlive.com/SPOILER"}],"rewards":[{"type":"Gamerscore","value":"20"}]}],"pagingInfo":{"continuationToken":"next","totalRecords":2}}`
			} else if partial.Load() {
				body = `{"achievements":[],"pagingInfo":{"totalRecords":2}}`
			} else {
				body = `{"achievements":[{"id":"b","serviceConfigId":"11111111-1111-4111-8111-111111111111","titleAssociations":[{"id":99}],"isSecret":false,"progressState":"Achieved","name":"Won","mediaAssets":[{"type":"Icon","url":"https://dlassets-ssl.xboxlive.com/synthetic"}],"rarity":{"currentPercentage":0},"rewards":[{"type":"Gamerscore","value":"50"}],"progression":{"timeUnlocked":"2020-01-01T00:00:00Z"}}],"pagingInfo":{"totalRecords":2}}`
			}
		case "displaycatalog.mp.microsoft.com":
			if req.Header.Get("Authorization") != "" || req.URL.Query().Get("market") != "FR" {
				t.Error("wrong Store request")
			}
			body = `{"Products":[{"ProductId":"9ABCDEF12345"}]}`
		case "userstats.xboxlive.com":
			body = `{"statlistscollection":[{"stats":[{"xuid":"42","scid":"11111111-1111-4111-8111-111111111111","name":"MinutesPlayed","value":"60"}]}]}`
			if minutesZero.Load() {
				body = strings.Replace(body, `"value":"60"`, `"value":"0"`, 1)
			}
			if absent.Load() {
				body = `{"statlistscollection":[]}`
			}
		default:
			t.Error("unexpected host")
			code = 403
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	start := func() Challenge {
		t.Helper()
		v, e := b.Start(ctx, "owner")
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	step := func(ctx context.Context) error {
		if e := b.PollAuthorization(ctx); e != nil {
			return e
		}
		return b.SyncBatch(ctx)
	}
	tick := func() {
		t.Helper()
		if e := step(ctx); e != nil {
			t.Fatal(e)
		}
	}
	challenge := start()
	if _, err = b.Authorization(ctx, "other", challenge.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-user authorization")
	}
	if err = b.Cancel(ctx, "owner", challenge.ID); err != nil {
		t.Fatal(err)
	}
	if state, _ := b.Authorization(ctx, "owner", challenge.ID); state != "cancelled" {
		t.Fatal(state)
	}
	challenge = start()
	execSQL(`UPDATE xbox_authorizations SET expires_at=now()`)
	tick()
	if state, _ := b.Authorization(ctx, "owner", challenge.ID); state != "expired" {
		t.Fatal(state)
	}
	challenge = start()
	delayConsent.Store(true)
	execSQL(`UPDATE xbox_authorizations SET poll_at=now()`)
	polled := make(chan error, 1)
	go func() { polled <- step(ctx) }()
	select {
	case <-consentStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("consent poll did not start")
	}
	if err = b.Cancel(ctx, "owner", challenge.ID); err != nil {
		t.Fatal(err)
	}
	delayConsent.Store(false)
	close(allowConsent)
	if err = <-polled; err != nil {
		t.Fatal(err)
	}
	if state, e := b.State(ctx, "owner"); e != nil || state.Connected {
		t.Fatal("cancelled poll installed connection")
	}
	start()
	execSQL(`UPDATE xbox_authorizations SET poll_at=now()`)
	tick()
	rows, err := b.Titles(ctx, "owner", 0, 10, "", "")
	if err != nil || len(rows) != 2 {
		t.Fatalf("union: %v %v", rows, err)
	}
	first, err := b.Title(ctx, "owner", "99")
	if err != nil || !first.Activity || !first.AchievementTitle || first.Seconds == nil || *first.Seconds != 3600 || first.Score == nil || *first.Score != 50 || *first.MaxScore != 70 || *first.Earned != 1 || *first.Possible != 2 {
		t.Fatalf("snapshot: %+v %v", first, err)
	}
	if first.StoreURL == nil || first.StoreDiagnostic != "verified_fr" || !strings.Contains(string(first.Platforms), "xbox-one") {
		t.Fatal("verified Store link and normalized device", first)
	}
	items, err := b.Achievements(ctx, "owner", "99", 0, 10)
	if err != nil || strings.Contains(string(items), "SPOILER") || !strings.Contains(string(items), `"accepted": 1`) || !strings.Contains(string(items), `"withheld": 1`) || !strings.Contains(string(items), `"rarity": 0`) {
		t.Fatal("invalid secret projection", err)
	}
	state, err := b.State(ctx, "owner")
	if err != nil || !state.Connected {
		t.Fatal(state, err)
	}
	data, _ := json.Marshal(state)
	if strings.Contains(string(data), "PRIVATE") {
		t.Fatal("credentials in API")
	}
	var ciphertext string
	if err = db.NewRaw(`SELECT refresh_cipher FROM xbox_connections`).Scan(ctx, &ciphertext); err != nil || !strings.HasPrefix(ciphertext, "enc:v1:") {
		t.Fatal("refresh stored in clear")
	}
	runs, err := b.Runs(ctx, "owner")
	if err != nil || len(runs) != 1 || runs[0].Status != "partial" || runs[0].TitlesProcessed != 2 || runs[0].CatalogRequests != 1 {
		t.Fatal(runs, err)
	}
	review, err := b.Titles(ctx, "owner", 0, 10, "game", "probable")
	if err != nil || len(review) != 1 || review[0].ID != "99" {
		t.Fatal(review, err)
	}
	if err = b.Approve(ctx, "other", "99", 9); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-account approval", err)
	}
	if err = b.Approve(ctx, "owner", "99", 99); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("unoffered candidate", err)
	}
	if err = b.Approve(ctx, "owner", "99", 9); err != nil {
		t.Fatal(err)
	}
	var summary map[string]any
	if err = json.Unmarshal(runs[0].Summary, &summary); err != nil || summary["discovered"] != float64(2) || summary["new"] != float64(2) || summary["achievements_complete"] != float64(2) || summary["discovery_coverage"] != "unknown" || summary["failed_tasks"] != float64(0) || summary["coverage_unknown_tasks"] != float64(1) || runs[0].Execution != "finished" {
		t.Fatal(summary, err)
	}
	if err = b.Link(ctx, "owner", "99", "p", nil); err != nil {
		t.Fatal(err)
	}
	var projected int
	if err = db.NewRaw("SELECT count(*) FROM progress_observations WHERE user_game_platform_id='p'").Scan(ctx, &projected); err != nil || projected != 0 {
		t.Fatal("disabled projection", err, projected)
	}
	enabled := true
	if err = b.Link(ctx, "owner", "99", "p", &enabled); err != nil {
		t.Fatal(err)
	}
	var stamps struct{ ObservedAt, PlaytimeAt, ProjectedAt time.Time }
	if err = db.NewRaw(`SELECT o.observed_at,t.playtime_at,o.projected_at FROM progress_observations o JOIN user_game_platforms p ON p.id=o.user_game_platform_id JOIN xbox_titles t ON t.external_game_id=p.external_game_id WHERE p.id='p'`).Scan(ctx, &stamps); err != nil || !stamps.ObservedAt.Equal(stamps.PlaytimeAt) || !stamps.ProjectedAt.After(stamps.PlaytimeAt) {
		t.Fatal(stamps, err)
	}
	enabled = false
	if err = b.Link(ctx, "owner", "99", "p", &enabled); err != nil {
		t.Fatal(err)
	}
	partial.Store(true)
	absent.Store(true)
	if err = b.Queue(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	tick()
	first, err = b.Title(ctx, "owner", "99")
	if err != nil || *first.AchievementStatus != "partial" || *first.Earned != 1 || *first.MinutesStatus != "absent" || *first.Seconds != 3600 {
		t.Fatal(first, err)
	}
	retained, err := b.Achievements(ctx, "owner", "99", 0, 10)
	if err != nil || !strings.Contains(string(retained), "https://dlassets-ssl.xboxlive.com/synthetic") || strings.Contains(string(retained), "SPOILER") {
		t.Fatal("partial media snapshot", string(retained), err)
	}
	var manual, observed, effective float64
	if err = db.NewRaw(`SELECT m.hours_played,o.hours_played,p.hours_played FROM user_game_platforms p JOIN progress_observations o ON o.user_game_platform_id=p.id JOIN progress_manual_overrides m ON m.user_game_platform_id=p.id WHERE p.id='p'`).Scan(ctx, &manual, &observed, &effective); err != nil || manual != 0 || observed != 1 || effective != 0 {
		t.Fatal(manual, observed, effective, err)
	}
	if _, err = b.Title(ctx, "other", "99"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("foreign title visible")
	}
	// Exercise a real PostgreSQL custom-format dump and restore on the isolated instance.
	result, _, e := ctr.Exec(ctx, []string{"sh", "-ec", "pg_dump -U rk -Fc rk -f /tmp/rk.dump && createdb -U rk restored && pg_restore --exit-on-error -U rk -d restored /tmp/rk.dump && test \"$(psql -U rk -d restored -Atc 'SELECT count(*) FROM xbox_titles WHERE earned=1 AND seconds=3600')\" = 1"})
	if e != nil || result != 0 {
		t.Fatalf("backup round trip: %d %v", result, e)
	}
	// Rehearse the diagnostics migration with historical Xbox, Steam and
	// manual data in place, independently of the fresh-schema migration.
	for _, direction := range []string{"down", "up"} {
		raw, err := migrations.FS.ReadFile("20261029000006_xbox_enrichment." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		execSQL(string(raw))
		var preserved bool
		err = db.NewRaw(`SELECT EXISTS(SELECT 1 FROM xbox_titles WHERE title_id='99' AND earned=1 AND seconds=3600)
		  AND EXISTS(SELECT 1 FROM external_games WHERE id='steam-ref')
		  AND EXISTS(SELECT 1 FROM progress_manual_overrides WHERE user_game_platform_id='p' AND hours_played=0)`).Scan(ctx, &preserved)
		if err != nil || !preserved {
			t.Fatal("historical progress after "+direction, err)
		}
	}
	absent.Store(false)
	minutesZero.Store(true)
	if err = b.Queue(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	tick()
	first, err = b.Title(ctx, "owner", "99")
	if err != nil || first.MinutesDiagnostic == nil || *first.MinutesDiagnostic != "observed_zero" || *first.MinutesStatus != "observed" || *first.Seconds != 0 {
		t.Fatal(first, err)
	}
	if err = db.NewRaw("SELECT hours_played FROM progress_observations WHERE user_game_platform_id='p'").Scan(ctx, &observed); err != nil || observed != 1 {
		t.Fatal("disabled platform changed", observed, err)
	}
	enabled = true
	if err = b.Link(ctx, "owner", "99", "p", &enabled); err != nil {
		t.Fatal(err)
	}
	if err = db.NewRaw("SELECT hours_played FROM progress_observations WHERE user_game_platform_id='p'").Scan(ctx, &observed); err != nil || observed != 0 {
		t.Fatal("latest zero missing", observed, err)
	}
	blocked.Store(true)
	if err = b.Queue(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- step(ctx) }()
	select {
	case <-barrier:
	case <-time.After(5 * time.Second):
		t.Fatal("sync did not start")
	}
	if err = b.Disconnect(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = b.Title(ctx, "owner", "99"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("late account write")
	}
	switchUser.Store(true)
	blocked.Store(false)
	start()
	execSQL(`UPDATE xbox_authorizations SET poll_at=now()`)
	tick()
	first, err = b.Title(ctx, "owner", "99")
	if err != nil || first.Seconds != nil || first.IGDB != nil {
		t.Fatal("previous account leaked", err)
	}
	rateLimited.Store(true)
	if err = b.Queue(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	tick()
	var delayed bool
	if err = db.NewRaw(`SELECT next_sync>now()+interval '175 seconds' FROM xbox_connections`).Scan(ctx, &delayed); err != nil || !delayed {
		t.Fatal("Retry-After not scheduled", err)
	}
	before := refreshes.Load()
	if err = b.Queue(ctx, "owner"); err != nil {
		t.Fatal(err)
	}
	tick()
	if refreshes.Load() != before {
		t.Fatal("manual request bypassed backoff")
	}
	rateLimited.Store(false)
	revoked.Store(true)
	execSQL(`UPDATE xbox_connections SET next_sync=now()`)
	tick()
	if state, e := b.State(ctx, "owner"); e != nil || state.Connected || !state.ReauthRequired {
		t.Fatal("revocation not recorded", e)
	}

}

func TestBackendMinutesAndRetryBoundaries(t *testing.T) {
	for _, tc := range []struct {
		value, status string
		seconds       int64
	}{{"0", "observed_zero", 0}, {"17", "observed", 1020}, {"-1", "invalid_negative", 0}, {"NaN", "invalid_conversion", 0}, {"9223372036854775807", "invalid_range", 0}} {
		raw := fmt.Sprintf(`{"statlistscollection":[{"stats":[{"xuid":"42","scid":"abc","name":"MinutesPlayed","value":%q}]}]}`, tc.value)
		n, status := parseMinutes(json.RawMessage(raw), "42", "abc")
		if tc.status != status || strings.HasPrefix(status, "observed") && (n == nil || *n != tc.seconds) || !strings.HasPrefix(status, "observed") && n != nil {
			t.Fatal(tc.value, status)
		}
	}
	if rateLimitDelay("120") != rateDelay(2*time.Minute) || rateLimitDelay("999999") != rateDelay(time.Hour) {
		t.Fatal("unbounded Retry-After")
	}
}
