package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
)

func TestMaintenanceMode_Toggle(t *testing.T) {
	SetMaintenanceMode(true)
	if !IsMaintenanceMode() {
		t.Error("expected maintenance mode on")
	}
	SetMaintenanceMode(false)
	if IsMaintenanceMode() {
		t.Error("expected maintenance mode off")
	}
}

func TestMaintenanceMiddleware_BlocksWhenActive(t *testing.T) {
	SetMaintenanceMode(true)
	defer SetMaintenanceMode(false)

	e := echo.New()
	e.Use(MaintenanceMiddleware())
	e.GET("/api/games", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	req := httptest.NewRequest(http.MethodGet, "/api/games", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}
}

func TestMaintenanceMiddleware_AllowsExemptEndpoints(t *testing.T) {
	paths := []string{"/metrics", "/static/app.css"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			SetMaintenanceMode(true)
			defer SetMaintenanceMode(false)

			e := echo.New()
			e.Use(MaintenanceMiddleware())
			e.GET(path, func(c *echo.Context) error {
				return c.String(http.StatusOK, "ok")
			})

			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("expected 200 for %s, got %d", path, rec.Code)
			}
		})
	}
}

func TestMaintenanceMiddleware_AllowsBrandIconAssets(t *testing.T) {
	paths := []string{"/logo.svg", "/favicon.svg", "/favicon.ico", "/apple-touch-icon.png"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			SetMaintenanceMode(true)
			defer SetMaintenanceMode(false)

			e := echo.New()
			e.Use(MaintenanceMiddleware())
			e.GET(path, func(c *echo.Context) error {
				return c.String(http.StatusOK, "ok")
			})

			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("expected 200 for %s, got %d", path, rec.Code)
			}
		})
	}
}

func TestMaintenanceMiddleware_BlocksDatabaseRoutesAndHealth(t *testing.T) {
	SetMaintenanceMode(true)
	defer SetMaintenanceMode(false)
	e := echo.New()
	e.Use(MaintenanceMiddleware())
	var calls atomic.Int32
	for _, path := range []string{"/health", "/api/auth/me", "/api/admin/backups", "/api/admin/backups/x/restore", "/api/admin/backups-other", "/api/auth/setup/admin", "/api/migrate/status"} {
		e.GET(path, func(c *echo.Context) error {
			calls.Add(1)
			return c.String(http.StatusOK, "unexpected")
		})
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: expected 503, got %d", path, rec.Code)
		}
		if path == "/health" && !strings.Contains(rec.Body.String(), "maintenance") {
			t.Error("health did not report maintenance")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("blocked route reached downstream handler")
	}
}

func maintenanceWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for maintenance test event")
	}
}

func TestMaintenanceMiddleware_DrainsOtherRequestsAndDefersReopen(t *testing.T) {
	SetMaintenanceMode(false)
	defer SetMaintenanceMode(false)
	e := echo.New()
	e.Use(MaintenanceMiddleware())
	entered := make(chan struct{})
	release := make(chan struct{})
	oldDone := make(chan struct{})
	drained := make(chan struct{})
	ownerReturn := make(chan struct{})
	ownerDone := make(chan struct{})
	var ownerErr error
	e.GET("/old", func(c *echo.Context) error {
		close(entered)
		<-release
		return c.NoContent(http.StatusOK)
	})
	e.POST("/restore", func(c *echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 5*time.Second)
		defer cancel()
		ownerErr = BeginMaintenance(ctx)
		if ownerErr == nil {
			SetMaintenanceMode(false)
		}
		close(drained)
		<-ownerReturn
		return c.NoContent(http.StatusOK)
	})
	e.GET("/new", func(c *echo.Context) error { return c.NoContent(http.StatusOK) })

	go func() {
		defer close(oldDone)
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/old", nil))
	}()
	maintenanceWait(t, entered)
	go func() {
		defer close(ownerDone)
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/restore", nil))
	}()
	// Admission has to close while the old request is still in flight.
	deadline := time.Now().Add(4 * time.Second)
	for !IsMaintenanceMode() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !IsMaintenanceMode() {
		close(release)
		close(ownerReturn)
		t.Fatal("maintenance did not close admission")
	}
	select {
	case <-drained:
		t.Error("owner did not wait for outstanding request")
	default:
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/new", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("new request not blocked: %d", rec.Code)
	}
	close(release)
	maintenanceWait(t, oldDone)
	maintenanceWait(t, drained)
	if ownerErr != nil {
		t.Errorf("drain failed: %v", ownerErr)
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/new", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Error("admission reopened before owner returned")
	}
	close(ownerReturn)
	maintenanceWait(t, ownerDone)
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/new", nil))
	if rec.Code != http.StatusOK || IsMaintenanceMode() {
		t.Fatalf("admission did not reopen: %d", rec.Code)
	}
}

func TestMaintenanceMiddleware_CancelledDrainStaysClosed(t *testing.T) {
	SetMaintenanceMode(false)
	defer SetMaintenanceMode(false)
	e := echo.New()
	e.Use(MaintenanceMiddleware())
	entered := make(chan struct{})
	release := make(chan struct{})
	oldDone := make(chan struct{})
	e.GET("/old", func(c *echo.Context) error {
		close(entered)
		<-release
		return c.NoContent(http.StatusOK)
	})
	var got error
	e.POST("/restore", func(c *echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 30*time.Millisecond)
		defer cancel()
		got = BeginMaintenance(ctx)
		return c.NoContent(http.StatusServiceUnavailable)
	})
	go func() {
		defer close(oldDone)
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/old", nil))
	}()
	maintenanceWait(t, entered)
	e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/restore", nil))
	close(release)
	maintenanceWait(t, oldDone)
	if !errors.Is(got, context.DeadlineExceeded) || !IsMaintenanceMode() {
		t.Fatalf("timeout must stay closed: %v", got)
	}
}

func TestMaintenanceMiddleware_UnownedRequestCannotStartDrain(t *testing.T) {
	SetMaintenanceMode(false)
	defer SetMaintenanceMode(false)
	if err := BeginMaintenance(context.Background()); err == nil || IsMaintenanceMode() {
		t.Fatal("unowned context was allowed to close gate")
	}
}
