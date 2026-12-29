package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/drzero42/nexorious/internal/usergame"
	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

func TestXboxCollectionProgressOverrides(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	app := newTestEcho(t, testDB, testCfg())
	user, session := setupUserGamesUser(t, testDB, app, "f4-owner")
	_, other := setupUserGamesUser(t, testDB, app, "f4-other")
	account := uuid.NewString()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(query, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO games(id,title) VALUES (116200,'Back 4 Blood'),(48000,'HELLDIVERS 2')")
	exec("INSERT INTO user_games(id,user_id,game_id,play_status) VALUES('owned',?,116200,'not_started'),('absent',?,48000,'not_started')", user, user)
	exec("INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42')", account, user)
	exec("INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,'fixture-only','{}')", user, account, uuid.NewString())
	for _, f := range []struct {
		id, game, platform string
		igdb               int
		seconds            *int
	}{
		{"console", "owned", "xbox-one", 116200, ptrXboxCount(67032)},
		{"pc", "owned", "pc-windows", 116200, ptrXboxCount(0)},
		{"missing", "absent", "pc-windows", 48000, nil},
	} {
		exec("INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id) VALUES(?,?,'microsoft-store',?,?,?)", f.id, user, f.id, f.id, f.igdb)
		exec("INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,external_game_id,sync_from_source) VALUES(?,?,?,'microsoft-store',?,true)", f.id, f.game, f.platform, f.id)
		exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,seconds,playtime_at,minutes_status)
			VALUES(?,?,?,?::bigint,CASE WHEN ?::bigint IS NOT NULL THEN '2026-10-29T12:00:00Z'::timestamptz END,
			CASE WHEN ?::bigint=0 THEN 'observed_zero' WHEN ?::bigint IS NOT NULL THEN 'observed' END)`,
			account, f.id, f.id, f.seconds, f.seconds, f.seconds, f.seconds)
	}
	exec(`UPDATE xbox_titles SET earned=15,possible=93,score=220,max_score=1380,
		achievements_at='2026-10-30T12:00:00Z',achievements='[{"name":"Secret achievement","secret":true}]'
		WHERE title_id='console'`)
	observedAt := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	sync := func(id string, hours float64, earned, total *int) {
		t.Helper()
		if err := testDB.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			return usergame.ObserveLinkedTitle(ctx, tx, user, id, account, &hours, earned, total, &observedAt)
		}); err != nil {
			t.Fatal(err)
		}
	}
	sync("console", 18.62, ptrXboxCount(15), ptrXboxCount(93))
	sync("pc", 0, nil, nil)

	type platform struct {
		ID       string
		Hours    *float64 `json:"hours_played"`
		Unlocked *int     `json:"achievements_unlocked"`
		Total    *int     `json:"achievements_total"`
		Playtime struct {
			Observed    *float64   `json:"observed_hours"`
			Manual      *float64   `json:"manual_hours"`
			ObservedAt  *time.Time `json:"observed_at"`
			ManualAt    *time.Time `json:"manual_updated_at"`
			ProjectedAt *time.Time `json:"projected_at"`
			Historical  bool
		}
		Achievements struct {
			ObservedUnlocked *int `json:"observed_unlocked"`
			ManualTotal      *int `json:"manual_total"`
		} `json:"achievement_progress"`
	}
	type total struct {
		Hours   *float64
		Partial bool
	}
	type detail struct {
		Platforms []platform
		Total     total     `json:"playtime_total"`
		Status    string    `json:"play_status"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	load := func(path string) detail {
		t.Helper()
		rec := getAuth(t, app, path, session)
		var data detail
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &data) != nil {
			t.Fatalf("GET %s %d: %s", path, rec.Code, rec.Body)
		}
		return data
	}
	fetch := func(id string) platform {
		t.Helper()
		for _, row := range load("/api/user-games/owned").Platforms {
			if row.ID == id {
				return row
			}
		}
		t.Fatalf("missing platform %s", id)
		return platform{}
	}
	path := "/api/user-games/owned/platforms/console"
	update := func(payload string, want int) {
		t.Helper()
		rec := putAuth(t, app, path, session, payload)
		if rec.Code != want {
			t.Fatalf("PUT %s returned %d: %s", payload, rec.Code, rec.Body)
		}
	}
	if game := load("/api/user-games/owned"); game.Total.Hours == nil || *game.Total.Hours != 18.62 || game.Total.Partial {
		t.Fatal(game.Total)
	}
	if value := fetch("pc"); value.Hours == nil || *value.Hours != 0 || value.Playtime.Observed == nil || *value.Playtime.Observed != 0 {
		t.Fatal(value)
	}
	if game := load("/api/user-games/absent"); game.Total.Hours != nil || game.Platforms[0].Playtime.Observed != nil {
		t.Fatal(game)
	}
	missing := "/api/user-games/absent/platforms/missing"
	if got := putAuth(t, app, missing, session, `{"hours_played":0}`).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	if game := load("/api/user-games/absent"); game.Total.Hours == nil || *game.Total.Hours != 0 {
		t.Fatal(game.Total)
	}
	if got := putAuth(t, app, missing, session, `{"clear_hours_override":true}`).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	if game := load("/api/user-games/absent"); game.Total.Hours != nil {
		t.Fatal(game.Total)
	}
	if stats := load("/api/user-games/stats"); stats.Total.Hours == nil || *stats.Total.Hours != 18.62 || !stats.Total.Partial {
		t.Fatal(stats.Total)
	}
	if got := putAuth(t, app, path, other, `{"hours_played":0}`).Code; got != http.StatusNotFound {
		t.Fatalf("foreign write returned %d", got)
	}
	initial := fetch("console")
	if initial.Playtime.ObservedAt == nil || !initial.Playtime.ObservedAt.Equal(observedAt) ||
		initial.Playtime.ProjectedAt == nil || !initial.Playtime.ProjectedAt.After(observedAt) {
		t.Fatal(initial.Playtime)
	}
	update(`{"hours_played":0,"achievements_unlocked":0}`, http.StatusOK)
	update(`{"achievements_total":50}`, http.StatusOK)
	exec(`UPDATE xbox_titles SET seconds=79200,earned=20 WHERE title_id='console'`)
	sync("console", 22, ptrXboxCount(20), ptrXboxCount(93))
	current := fetch("console")
	if *current.Hours != 0 || *current.Playtime.Manual != 0 || current.Playtime.ManualAt == nil ||
		*current.Unlocked != 0 || *current.Total != 50 || *current.Achievements.ObservedUnlocked != 20 {
		t.Fatal(current)
	}

	for _, bad := range []string{
		`{"achievements_unlocked":-1}`, `{"achievements_unlocked":2.5}`, `{"achievements_unlocked":51}`,
		`{"achievements_unlocked":1,"achievements_total":0}`,
	} {
		update(bad, http.StatusBadRequest)
	}
	update(`{"achievements_total":0}`, http.StatusOK)
	update(`{"clear_achievements_unlocked_override":true}`, http.StatusBadRequest)
	update(`{"clear_achievements_total_override":true}`, http.StatusOK)
	update(`{"clear_achievements_unlocked_override":true}`, http.StatusOK)
	projection := "/api/sync/xbox/titles/console/platforms/console"
	if got := putAuth(t, app, projection, session, `{"sync_from_source":false}`); got.Code != http.StatusNoContent {
		t.Fatalf("pause: %d %s", got.Code, got.Body)
	}
	exec(`UPDATE xbox_titles SET seconds=90000,minutes_status='http_429',playtime_at='2026-10-31T12:00:00Z' WHERE title_id='console'`)
	update(`{"clear_hours_override":true}`, http.StatusOK)
	current = fetch("console")
	if current.Playtime.Manual != nil || *current.Hours != 25 || *current.Playtime.Observed != 25 ||
		!current.Playtime.Historical || *current.Unlocked != 20 || *current.Total != 93 {
		t.Fatal(current)
	}
	if got := putAuth(t, app, projection, session, `{"sync_from_source":true}`); got.Code != http.StatusNoContent {
		t.Fatalf("resume: %d %s", got.Code, got.Body)
	}
	if got := fetch("console"); !got.Playtime.ObservedAt.Equal(*current.Playtime.ObservedAt) {
		t.Fatal("resuming changed the provider observation date", got)
	}
	var unchanged bool
	if err := testDB.NewRaw(`SELECT score=220 AND max_score=1380 AND achievements->0->>'secret'='true'
		FROM xbox_titles WHERE external_game_id='console'`).Scan(ctx, &unchanged); err != nil || !unchanged {
		t.Fatalf("Xbox achievement snapshot changed: %v", err)
	}

	game := load("/api/user-games/owned")
	if game.Status != "not_started" {
		t.Fatalf("unexpected automatic status change: %s", game.Status)
	}
	gamePath := "/api/user-games/owned"
	if got := putAuth(t, app, gamePath, session, `{"play_status":"shelved"}`).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	stale := fmt.Sprintf(`{"play_status":"in_progress","if_updated_at":%q}`, game.UpdatedAt.Format(time.RFC3339Nano))
	if got := putAuth(t, app, gamePath, session, stale).Code; got != http.StatusConflict {
		t.Fatalf("outdated suggestion returned %d", got)
	}
	if game = load(gamePath); game.Status != "shelved" {
		t.Fatal(game.Status)
	}
	if got := putAuth(t, app, gamePath, session, `{"play_status":"not_started"}`).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	game = load(gamePath)
	accept := fmt.Sprintf(`{"play_status":"in_progress","if_updated_at":%q}`, game.UpdatedAt.Format(time.RFC3339Nano))
	if got := putAuth(t, app, gamePath, session, accept).Code; got != http.StatusOK || load(gamePath).Status != "in_progress" {
		t.Fatal(got)
	}
	exec("UPDATE xbox_connections SET refresh_cipher=NULL WHERE user_id=?", user)
	if got := fetch("console"); got.Hours != nil || got.Playtime.Observed != nil {
		t.Fatal(got)
	}
	if got := load(gamePath); got.Total.Hours != nil {
		t.Fatal(got.Total)
	}
	rec := getAuth(t, app, path+"/xbox-progress", session)
	var achievements xboxnetwork.AchievementPage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &achievements) != nil ||
		achievements.Available || achievements.EffectiveUnlocked != nil || achievements.EffectiveTotal != nil {
		t.Fatalf("inactive account exposed a prior snapshot or its projection: %s", rec.Body)
	}
	exec("UPDATE xbox_connections SET refresh_cipher='fixture-only' WHERE user_id=?", user)
	if got := fetch("console"); got.Hours == nil || *got.Hours != 25 {
		t.Fatal(got)
	}
}
