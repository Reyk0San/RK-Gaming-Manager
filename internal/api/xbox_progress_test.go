package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/google/uuid"
)

func TestXboxPlatformAchievements(t *testing.T) {
	truncateAllTables(t)
	ctx := context.Background()
	app := newTestEcho(t, testDB, testCfg())
	owner, token := setupUserGamesUser(t, testDB, app, "xbox-progress-owner")
	other, foreign := setupUserGamesUser(t, testDB, app, "xbox-progress-other")
	account, epoch, otherAccount, switched := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := testDB.NewRaw(q, args...).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO games(id,title) VALUES(116200,'Back 4 Blood'),(1003,'Unavailable')`)
	exec(`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42'),(?,?,'42'),(?,?,'84')`, account, owner, otherAccount, other, switched, owner)
	exec(`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile)
		VALUES(?,?,?,2,'fixture-only','{}'),(?,?,?,1,'fixture-only','{}')`, owner, account, epoch, other, otherAccount, uuid.NewString())
	exec(`INSERT INTO user_games(id,user_id,game_id) VALUES('owned',?,116200),('other',?,116200),('absent',?,1003)`, owner, other, owner)
	for _, f := range []struct {
		user, account, game, key, platform string
		igdb                               int
		unlocked, total                    *int
		snapshot                           any
	}{
		{owner, account, "owned", "console", "xbox-one", 116200, ptrXboxCount(2), ptrXboxCount(4), `[
			{"name":"Zulu","unlocked":true,"gamerscore":220,"description":"do this","rarity":12.5,"unlocked_at":"2026-10-29T12:00:00Z","image_url":"https://dlassets-ssl.xboxlive.com/synthetic"},
			{"name":"HIDDEN QUERY","description":"HIDDEN DETAIL","secret":true,"unlocked":false,"rarity":0.001,"unlocked_at":"2020-01-01T00:00:00Z","image_url":"https://dlassets-ssl.xboxlive.com/protected","gamerscore":20},
			{"name":"Alpha","unlocked":false,"gamerscore":1100,"image_url":"https://images-eds-ssl.xboxlive.com/image?url=https://untrusted.invalid/private"},
			{"name":"Unlocked secret","description":"Public on unlock","secret":true,"unlocked":true,"gamerscore":40,"rarity":0,"unlocked_at":"2026-10-29T13:00:00Z"}
		]`},
		{owner, account, "owned", "pc", "pc-windows", 116200, ptrXboxCount(0), ptrXboxCount(1), `[{"name":"PC-only","unlocked":false,"gamerscore":100}]`},
		{owner, account, "owned", "series", "xbox-series", 116200, ptrXboxCount(1), ptrXboxCount(1), `[{"name":"Series-only","unlocked":true}]`},
		{other, otherAccount, "other", "foreign", "xbox-one", 116200, ptrXboxCount(1), ptrXboxCount(1), `[{"name":"Other-only","unlocked":true,"gamerscore":99}]`},
		{owner, account, "absent", "unavailable", "pc-windows", 1003, nil, nil, nil},
	} {
		exec(`INSERT INTO external_games(id,user_id,storefront,external_id,title,resolved_igdb_id) VALUES(?,?,'microsoft-store',?,?,?)`,
			f.key, f.user, f.key, f.key, f.igdb)
		exec(`INSERT INTO user_game_platforms(id,user_game_id,platform,storefront,external_game_id,sync_from_source)
			VALUES(?,?,?,'microsoft-store',?,true)`, f.key, f.game, f.platform, f.key)
		exec(`INSERT INTO xbox_titles(account_id,title_id,external_game_id,achievements,earned,possible,achievement_status,achievements_at)
			VALUES(?,?,?,?::jsonb,?,?,'complete',?)`, f.account, f.key, f.key, f.snapshot, f.unlocked, f.total, func() any {
			if f.snapshot == nil {
				return nil
			}
			return "2026-10-29T15:00:00Z"
		}())
	}
	exec(`INSERT INTO progress_manual_overrides(user_game_platform_id,achievements_unlocked) VALUES('console',0)`)
	exec(`UPDATE user_game_platforms SET achievements_unlocked=0,achievements_total=4,sync_from_source=false WHERE id='console'`)
	const base = "/api/user-games/"
	path := func(game, platform string) string { return base + game + "/platforms/" + platform + "/xbox-progress" }
	load := func(url, session string) xboxnetwork.AchievementPage {
		t.Helper()
		got := getAuth(t, app, url, session)
		var view xboxnetwork.AchievementPage
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &view) != nil || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("read Xbox progress %d %s", got.Code, got.Body)
		}
		if strings.Contains(got.Body.String(), "HIDDEN") || strings.Contains(got.Body.String(), "protected") ||
			strings.Contains(got.Body.String(), "untrusted.invalid") || strings.Contains(got.Body.String(), "fixture-only") {
			t.Fatal("snapshot exposed withheld text, media or credentials", got.Body)
		}
		return view
	}
	console := path("owned", "console")
	summary := load(console, token)
	if !summary.Available || summary.Historical || summary.SyncFromSource || !summary.HasRarity ||
		summary.ObservationAt == nil || summary.ObservationAt.UTC().Format("15:04") != "15:00" ||
		summary.Unlocked == nil || *summary.Unlocked != 2 || *summary.Total != 4 ||
		summary.EarnedScore == nil || *summary.EarnedScore != 260 || *summary.TotalScore != 1380 ||
		summary.ManualUnlocked == nil || *summary.ManualUnlocked != 0 || *summary.EffectiveUnlocked != 0 {
		t.Fatalf("wrong summary %+v", summary)
	}
	if len(summary.Items) != 4 || summary.Items[0].ImageURL == "" || summary.Items[2].ImageURL != "" ||
		summary.Items[1].Name != "Secret achievement" || summary.Items[1].Rarity != nil || summary.Items[1].UnlockedAt != nil ||
		summary.Items[1].Gamerscore == nil || summary.Items[3].Description != "Public on unlock" || summary.Items[3].Rarity == nil || *summary.Items[3].Rarity != 0 {
		t.Fatal(summary.Items)
	}
	for i, want := range []string{"Alpha", "Secret achievement", "Unlocked secret", "Zulu"} {
		page := load(fmt.Sprintf("%s?sort=name&limit=1&offset=%d", console, i), token)
		if len(page.Items) != 1 || page.Items[0].Name != want || page.HasMore != (i < 3) || page.FilteredTotal != 4 {
			t.Fatal(i, page)
		}
	}
	for suffix, want := range map[string]string{
		"?sort=date&status=unlocked": "Unlocked secret", "?sort=rarity": "Unlocked secret",
		"?sort=gamerscore&status=locked": "Alpha", "?q=public&status=secret": "Unlocked secret", "?q=do+this": "Zulu",
	} {
		page := load(console+suffix, token)
		if len(page.Items) == 0 || page.Items[0].Name != want {
			t.Fatal(suffix, page)
		}
	}
	if page := load(console+"?q=HIDDEN", token); page.FilteredTotal != 0 {
		t.Fatal("matched withheld text", page)
	}
	if page := load(console+"?status=secret", token); page.FilteredTotal != 2 {
		t.Fatal(page)
	}
	if page := load(path("owned", "pc"), token); !page.Available || *page.Unlocked != 0 || *page.EarnedScore != 0 || page.Items[0].Name != "PC-only" {
		t.Fatal(page)
	}
	if page := load(path("owned", "series"), token); !page.Available || *page.Unlocked != 1 || page.EarnedScore != nil || page.TotalScore != nil {
		t.Fatal(page)
	}
	if page := load(path("absent", "unavailable"), token); page.Available || page.Unlocked != nil || page.EarnedScore != nil || page.ObservationAt != nil {
		t.Fatal(page)
	}
	if page := load(path("other", "foreign"), foreign); page.Items[0].Name != "Other-only" {
		t.Fatal(page)
	}
	for _, url := range []string{console, path("other", "console")} {
		if r := getAuth(t, app, url, foreign); r.Code != 404 {
			t.Fatal("foreign platform readable", r.Code)
		}
	}
	for _, suffix := range []string{"?limit=101", "?offset=-1", "?sort=unknown", "?status=other"} {
		if r := getAuth(t, app, console+suffix, token); r.Code != 400 {
			t.Fatal(suffix, r.Code)
		}
	}
	exec(`UPDATE xbox_titles SET achievement_status='partial',last_attempt_at=now() WHERE external_game_id='console'`)
	if page := load(console, token); !page.Available || !page.Historical || !page.ObservationAt.Equal(*summary.ObservationAt) {
		t.Fatal(page)
	}
	exec(`UPDATE xbox_titles SET achievement_status='partial' WHERE external_game_id='unavailable'`)
	if page := load(path("absent", "unavailable"), token); page.Available || page.Historical {
		t.Fatal(page)
	}
	exec(`UPDATE xbox_connections SET refresh_cipher=NULL WHERE user_id=?`, owner)
	if page := load(console, token); page.Available || len(page.Items) != 0 || page.ManualUnlocked == nil {
		t.Fatal(page)
	}
	exec(`DELETE FROM xbox_connections WHERE user_id=?`, owner)
	if page := load(console, token); page.Available {
		t.Fatal(page)
	}
	exec(`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,'fixture-only','{}')`, owner, switched, uuid.NewString())
	if page := load(console, token); page.Available {
		t.Fatal(page)
	}
	exec(`UPDATE xbox_connections SET account_id=?,epoch=?,generation=1 WHERE user_id=?`, account, uuid.NewString(), owner)
	if page := load(console, token); !page.Historical || !page.Available {
		t.Fatal(page)
	}
}
func ptrXboxCount(n int) *int { return &n }
