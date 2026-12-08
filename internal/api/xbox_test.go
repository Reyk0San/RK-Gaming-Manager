package api_test

import (
	"context"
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
	_, foreign := setupUserGamesUser(t, testDB, app, "xbox-other")
	account := uuid.NewString()
	for _, q := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO xbox_accounts(id,user_id,xuid) VALUES(?,?,'42')`, []any{account, user}},
		{`INSERT INTO xbox_connections(user_id,account_id,epoch,generation,refresh_cipher,profile) VALUES(?,?,?,1,'PRIVATE','{"gamertag":"sample"}')`, []any{user, account, uuid.NewString()}},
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
	if r := getAuth(t, app, root+"/profile", foreign); r.Code != 404 {
		t.Fatal("foreign profile accessible", r.Code)
	}
	if r := getAuth(t, app, root+"/titles?limit=999", token); r.Code != 400 {
		t.Fatal("unbounded pagination", r.Code)
	}
}
