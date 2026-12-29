package middleware

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/labstack/echo/v5"
)

type maintenanceRequestKey struct{}

type maintenanceRequest struct {
	active  bool
	counted bool
}

var (
	mu               sync.Mutex
	maintenanceMode  bool
	activeRequests   int
	maintenanceOwner *maintenanceRequest
	drainDone        chan struct{}
	reopenPending    bool
)

// SetMaintenanceMode retains the legacy toggle. An owner that requests
// reopening cannot admit new work until its own HTTP handler returns.
func SetMaintenanceMode(enabled bool) {
	mu.Lock()
	defer mu.Unlock()
	if enabled {
		maintenanceMode = true
		reopenPending = false
		return
	}
	if maintenanceOwner != nil {
		reopenPending = true
		return
	}
	maintenanceMode = false
	reopenPending = false
	drainDone = nil
}

func IsMaintenanceMode() bool {
	mu.Lock()
	defer mu.Unlock()
	return maintenanceMode
}

// BeginMaintenance atomically closes admission and drains every other
// admitted request. Only the server-issued request lease may exclude itself.
// Cancellation leaves the gate closed; no destructive work may follow it.
func BeginMaintenance(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lease, _ := ctx.Value(maintenanceRequestKey{}).(*maintenanceRequest)
	mu.Lock()
	if lease == nil || !lease.active || !lease.counted {
		mu.Unlock()
		return errors.New("maintenance requires an active request lease")
	}
	if maintenanceMode {
		mu.Unlock()
		return errors.New("maintenance already active")
	}
	maintenanceMode = true
	maintenanceOwner = lease
	reopenPending = false
	lease.counted = false
	activeRequests--
	drainDone = make(chan struct{})
	wait := drainDone
	signalDrainLocked()
	mu.Unlock()

	select {
	case <-wait:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func signalDrainLocked() {
	if activeRequests == 0 && drainDone != nil {
		close(drainDone)
		drainDone = nil
	}
}

func finishMaintenanceRequest(lease *maintenanceRequest) {
	mu.Lock()
	defer mu.Unlock()
	lease.active = false
	if lease.counted {
		lease.counted = false
		activeRequests--
	}
	if maintenanceOwner == lease {
		maintenanceOwner = nil
		if reopenPending {
			maintenanceMode = false
		}
		reopenPending = false
	}
	signalDrainLocked()
}

// Only exact, read-only static/metrics routes are exempt while closed.
// Health is rendered here in maintenance, without invoking downstream gates
// or a database-dependent handler. Auth and backup endpoints are NOT exempt.
func maintenanceAsset(req *http.Request) bool {
	if req.Method != http.MethodGet {
		return false
	}
	switch req.URL.Path {
	case "/metrics", "/static/app.css", "/logo.svg", "/favicon.svg", "/favicon.ico", "/apple-touch-icon.png":
		return true
	default:
		return false
	}
}

func MaintenanceMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			mu.Lock()
			if maintenanceMode {
				mu.Unlock()
				if maintenanceAsset(req) {
					return next(c)
				}
				if req.Method == http.MethodGet && req.URL.Path == "/health" {
					return c.JSON(http.StatusServiceUnavailable, map[string]any{
						"status": "maintenance", "maintenance_mode": true,
					})
				}
				return c.JSON(http.StatusServiceUnavailable, map[string]any{
					"error":            "Service Unavailable",
					"detail":           "Restore in progress",
					"maintenance_mode": true,
				})
			}
			lease := &maintenanceRequest{active: true, counted: true}
			activeRequests++
			mu.Unlock()
			defer finishMaintenanceRequest(lease)

			c.SetRequest(req.WithContext(context.WithValue(req.Context(), maintenanceRequestKey{}, lease)))
			return next(c)
		}
	}
}
