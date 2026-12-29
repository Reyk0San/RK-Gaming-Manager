package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/uptrace/bun"
	"golang.org/x/crypto/bcrypt"

	"github.com/drzero42/nexorious/internal/api"
	"github.com/drzero42/nexorious/internal/auth"
	"github.com/drzero42/nexorious/internal/backup"
	"github.com/drzero42/nexorious/internal/config"
	maint "github.com/drzero42/nexorious/internal/middleware"
	"github.com/drzero42/nexorious/internal/migrate"
)

func TestRestoreAuthRealArchiveAndHTTP(t *testing.T) {
	if testing.Short() {
		t.Skip("requires isolated PostgreSQL")
	}
	backup.CheckTools()
	if !backup.PgDumpAvailable() || !backup.PsqlAvailable() {
		t.Fatal("qualification requires PostgreSQL client tools")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const name = "serve_restore_auth"
	db := freshDB(t, name)
	mg := migrate.NewMigrator(db)
	if err := runStartupMigrations(ctx, db, mg, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	db.SetMaxIdleConns(serveBunIdleConns)
	dsn := strings.Replace(testDSN, "/nexorious_test?", "/"+name+"?", 1)
	svc := backup.NewService(db, dsn, t.TempDir(), t.TempDir(), "auth-test")

	// Real application handlers and middleware, with synthetic users only.
	maint.SetMaintenanceMode(false)
	t.Cleanup(func() { maint.SetMaintenanceMode(false) })
	e := echo.New()
	e.Use(maint.MaintenanceMiddleware())
	ah := api.NewAuthHandler(db, &config.Config{SessionExpireDays: 30})
	e.POST("/api/auth/login", ah.HandleLogin)
	e.GET("/api/auth/me", ah.HandleGetMe, auth.AuthMiddleware(db))
	e.POST("/api/auth/api-keys", ah.HandleCreateAPIKey, auth.AuthMiddleware(db))
	request := func(method, path, body string, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec
	}
	login := func(username string) *http.Cookie {
		t.Helper()
		rec := request(http.MethodPost, "/api/auth/login", `{"username":"`+username+`","password":"restore-test-password"}`, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s status=%d", username, rec.Code)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == "session_id" && c.Value != "" {
				return c
			}
		}
		t.Fatal("login did not issue a session cookie")
		return nil
	}
	newKey := func(cookie *http.Cookie) string {
		t.Helper()
		rec := request(http.MethodPost, "/api/auth/api-keys", `{"name":"test-key"}`, cookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("create API key status=%d", rec.Code)
		}
		var payload struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload.Key == "" {
			t.Fatal("API key response missing key")
		}
		return payload.Key
	}
	expect := func(cookie *http.Cookie, key string, want int) {
		t.Helper()
		rec := request(http.MethodGet, "/api/auth/me", "", cookie, key)
		if rec.Code != want {
			t.Fatalf("authenticated endpoint status=%d, want %d", rec.Code, want)
		}
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("restore-test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for i, user := range []string{"restore-admin", "restore-user"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO users (id, username, password_hash, is_active, is_admin) VALUES (?, ?, ?, true, ?)", user, user, string(hash), i == 0); err != nil {
			t.Fatal(err)
		}
	}
	adminOld, userOld := login("restore-admin"), login("restore-user")
	adminKey, userKey := newKey(adminOld), newKey(userOld)
	expect(adminOld, "", http.StatusOK)
	expect(userOld, "", http.StatusOK)
	expect(nil, adminKey, http.StatusOK)
	expect(nil, userKey, http.StatusOK)
	var touchedSessions, touchedKeys int
	if err := db.QueryRowContext(ctx, `
SELECT (SELECT count(*) FROM public.user_sessions WHERE last_used_at IS NOT NULL),
       (SELECT count(*) FROM public.api_keys WHERE last_used_at IS NOT NULL)
`).Scan(&touchedSessions, &touchedKeys); err != nil || touchedSessions != 2 || touchedKeys != 2 {
		t.Fatalf("authentication bookkeeping incomplete after HTTP: sessions=%d keys=%d err=%v", touchedSessions, touchedKeys, err)
	}

	id, err := svc.CreateBackup("manual")
	if err != nil {
		t.Fatal(err)
	}
	// Revoke the archived credentials in live state, then issue new ones.
	// An insecure restoration would resurrect the archived credentials.
	if _, err := db.ExecContext(ctx, "DELETE FROM public.user_sessions"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE public.api_keys SET revoked_at=now()"); err != nil {
		t.Fatal(err)
	}
	liveCookie := login("restore-admin")
	liveKey := newKey(liveCookie)
	expect(liveCookie, "", http.StatusOK)
	expect(nil, liveKey, http.StatusOK)

	opts := backup.RestoreOpts{
		SetMaintenance: maint.SetMaintenanceMode,
		ShutdownPool:   func() {},
		StopScheduler:  func() {},
		CloseDB:        func() error { return drainRestoreBun(db) },
		ReconnectDB: func() (*bun.DB, error) {
			return db, reconnectRestoreBun(ctx, db)
		},
		RebuildServices: func(*bun.DB) error {
			expect(adminOld, "", http.StatusServiceUnavailable)
			return nil
		},
		ReinitMigrator: func(newDB *bun.DB) error {
			if err := mg.ReinitAfterRestore(ctx, newDB); err != nil {
				return err
			}
			return backup.VerifyRestoredAuth(ctx, newDB)
		},
		SetAppState:  func(string) {},
		MaxMigration: migrate.LatestMigration(),
		MinMigration: migrate.MinRestorableMigration,
	}
	if err := svc.RestoreBackup(id, opts); err != nil {
		t.Fatal(err)
	}
	if maint.IsMaintenanceMode() || mg.State() != migrate.AppStateReady {
		t.Fatal("restore did not reach ready state")
	}
	if err := backup.VerifyRestoredAuth(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, old := range []*http.Cookie{adminOld, userOld, liveCookie} {
		expect(old, "", http.StatusUnauthorized)
	}
	for _, old := range []string{adminKey, userKey, liveKey} {
		expect(nil, old, http.StatusUnauthorized)
	}
	adminNew, userNew := login("restore-admin"), login("restore-user")
	expect(adminNew, "", http.StatusOK)
	expect(userNew, "", http.StatusOK)
	expect(nil, newKey(adminNew), http.StatusOK)
	expect(nil, newKey(userNew), http.StatusOK)
	t.Log("old sessions and API keys rejected (401); new credentials for both users accepted (200)")
}
