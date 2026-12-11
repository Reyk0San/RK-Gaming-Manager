package api_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestXboxAuthenticatedViews(t *testing.T) {
	truncateAllTables(t)
	app := newTestEcho(t, testDB, testCfg())
	user, token := setupUserGamesUser(t, testDB, app, "xbox-owner")
	other, foreign := setupUserGamesUser(t, testDB, app, "xbox-other")
	account, epoch, otherAccount, otherEpoch := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42')`, []any{account, user}},
		{`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,'PRIVATE','{"gamertag":"sample"}')`, []any{user, account, epoch}},
		{`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42')`, []any{otherAccount, other}},
		{`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,'PRIVATE-OTHER','{}')`, []any{other, otherAccount, otherEpoch}},
		{`INSERT INTO external_games(id,user_id,storefront,external_id,title) VALUES('private-title',?,'microsoft-store','99','Owner only')`, []any{user}},
		{`INSERT INTO xbox_titles(account_id,title_id,external_game_id,platforms) VALUES(?,'99','private-title',ARRAY['xbox-one'])`, []any{account}},
	} {
		if _, err := testDB.NewRaw(q.q, q.args...).Exec(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	const root = "/api/sync/xbox"
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, root+"/profile", nil))
	if rec.Code != 401 {
		t.Fatal(rec.Code)
	}
	owner := getAuth(t, app, root+"/profile", token)
	if owner.Code != 200 || owner.Header().Get("Cache-Control") != "no-store" || !strings.Contains(owner.Body.String(), "sample") || strings.Contains(owner.Body.String(), "PRIVATE") {
		t.Fatal("unsafe profile response", owner.Code)
	}
	if r := getAuth(t, app, root+"/titles/99", foreign); r.Code != 404 {
		t.Fatal("foreign profile accessible", r.Code)
	}
	if r := getAuth(t, app, root+"/titles?limit=999", token); r.Code != 400 {
		t.Fatal("unbounded pagination", r.Code)
	}
	if r := getAuth(t, app, root+"/discovery?limit=999", token); r.Code != 400 {
		t.Fatal("unbounded discovery pagination", r.Code)
	}
	if r := getAuth(t, app, root+"/discovery?platform=playstation-5", token); r.Code != 400 {
		t.Fatal("invalid Xbox platform accepted", r.Code)
	}
	if r := getAuth(t, app, root+"/discovery", token); r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(r.Body.String(), "Owner only") || strings.Contains(r.Body.String(), "PRIVATE") {
		t.Fatal("unexpected discovery response", r.Code)
	}
	if r := getAuth(t, app, root+"/discovery", foreign); r.Code != 200 || strings.Contains(r.Body.String(), "Owner only") ||
		strings.Contains(r.Body.String(), epoch) || strings.Contains(r.Body.String(), "PRIVATE") {
		t.Fatal("discovery leaked for shared XUID", r.Code)
	}
	payload := fmt.Sprintf(`{"epoch":%q,"igdb_id":42,"platform":"xbox-one","ownership_status":"owned","sync_from_source":true,"user_id":%q,"xuid":"42"}`, otherEpoch, user)
	if r := postAuth(t, app, root+"/titles/99/import", foreign, payload); r.Code != 404 {
		t.Fatal("foreign import allowed", r.Code)
	}
	if r := putAuth(t, app, root+"/titles/99/match", foreign, fmt.Sprintf(`{"igdb_id":42,"epoch":%q,"manual":true}`, otherEpoch)); r.Code != 404 {
		t.Fatal("foreign match allowed", r.Code)
	}
	if r := postAuth(t, app, root+"/titles/99/import", token, payload); r.Code != 409 {
		t.Fatal("foreign epoch accepted", r.Code)
	}

}
