// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	sharkfinv1 "github.com/Work-Fort/Proto/gen/go/workfort/sharkfin/v1"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/Work-Fort/sharkfin/pkg/domain"
	"github.com/Work-Fort/sharkfin/pkg/teams"
)

// Health statuses and their HTTP codes (WorkFort convention: 200 ok,
// 218 degraded, 503 unhealthy).
const (
	healthOK        = "ok"
	healthDegraded  = "degraded"
	healthUnhealthy = "unhealthy"

	statusDegraded = 218

	// dbPingTimeout bounds the database ping of one health check.
	dbPingTimeout = 2 * time.Second
	// notificationErrorWindow is how long a delivery error keeps the
	// notifications check degraded.
	notificationErrorWindow = 5 * time.Minute
)

// hiveHealthSource is implemented by *teams.Directory.
type hiveHealthSource interface {
	Health() teams.Health
}

// healthChecker runs the readiness checks shared by /v1/health and /metrics.
type healthChecker struct {
	store   domain.Store
	hub     *Hub
	metrics *Metrics
	version string
	// notifications is true when outbound webhooks are wired.
	notifications bool
	dbPing        prometheus.Histogram

	mu   sync.RWMutex
	hive hiveHealthSource
}

func newHealthChecker(store domain.Store, hub *Hub, metrics *Metrics, version string, notifications bool) *healthChecker {
	return &healthChecker{
		store:         store,
		hub:           hub,
		metrics:       metrics,
		version:       version,
		notifications: notifications,
		dbPing: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "sharkfin_database_ping_duration_seconds",
			Help:    "Duration of the database health ping.",
			Buckets: []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2},
		}),
	}
}

// setHive enables the Hive check; nil disables it.
func (h *healthChecker) setHive(src hiveHealthSource) {
	h.mu.Lock()
	h.hive = src
	h.mu.Unlock()
}

func (h *healthChecker) check() *sharkfinv1.SharkfinHealth {
	rep := &sharkfinv1.SharkfinHealth{Status: healthOK, Version: h.version, Checks: map[string]*sharkfinv1.SharkfinHealthCheck{}}
	rep.Checks["database"] = h.checkDatabase()
	rep.Checks["websocket"] = h.checkWebSocket()
	h.mu.RLock()
	hive := h.hive
	h.mu.RUnlock()
	if hive != nil {
		rep.Checks["hive"] = checkHive(hive.Health())
	}
	if h.notifications {
		rep.Checks["notifications"] = h.checkNotifications()
	}
	for _, c := range rep.Checks {
		switch {
		case c.Status == healthUnhealthy:
			rep.Status = healthUnhealthy
		case c.Status == healthDegraded && rep.Status == healthOK:
			rep.Status = healthDegraded
		}
	}
	return rep
}

func (h *healthChecker) checkDatabase() *sharkfinv1.SharkfinHealthCheck {
	ctx, cancel := context.WithTimeout(context.Background(), dbPingTimeout)
	defer cancel()
	start := time.Now()
	err := h.store.Ping(ctx)
	elapsed := time.Since(start)
	h.dbPing.Observe(elapsed.Seconds())
	ms := float64(elapsed.Microseconds()) / 1000
	if err != nil {
		return &sharkfinv1.SharkfinHealthCheck{Status: healthUnhealthy, LatencyMs: &ms, Error: err.Error()}
	}
	return &sharkfinv1.SharkfinHealthCheck{Status: healthOK, LatencyMs: &ms}
}

func (h *healthChecker) checkWebSocket() *sharkfinv1.SharkfinHealthCheck {
	if h.hub.Closed() {
		return &sharkfinv1.SharkfinHealthCheck{Status: healthUnhealthy, Error: "the WebSocket hub is shut down"}
	}
	return &sharkfinv1.SharkfinHealthCheck{Status: healthOK, Detail: fmt.Sprintf("%d connections", h.hub.ClientCount())}
}

// checkHive never reports unhealthy: a Hive outage must not take Sharkfin out
// of rotation.
func checkHive(st teams.Health) *sharkfinv1.SharkfinHealthCheck {
	switch {
	case st.LastPollErr != nil:
		c := &sharkfinv1.SharkfinHealthCheck{Status: healthDegraded, Error: st.LastPollErr.Error()}
		if st.Usable != nil {
			c.Detail = st.Usable.Error()
		} else {
			c.Detail = "using the saved team list"
		}
		return c
	case st.Usable != nil:
		return &sharkfinv1.SharkfinHealthCheck{Status: healthDegraded, Error: st.Usable.Error()}
	}
	c := &sharkfinv1.SharkfinHealthCheck{Status: healthOK}
	if !st.LastPollAt.IsZero() {
		c.Detail = "last sync " + st.LastPollAt.UTC().Format(time.RFC3339)
	}
	return c
}

// checkNotifications never reports unhealthy: a failing receiver is not ours.
func (h *healthChecker) checkNotifications() *sharkfinv1.SharkfinHealthCheck {
	last := h.metrics.lastNotificationError()
	if !last.IsZero() && time.Since(last) < notificationErrorWindow {
		return &sharkfinv1.SharkfinHealthCheck{Status: healthDegraded, Error: "delivery failed at " + last.UTC().Format(time.RFC3339)}
	}
	return &sharkfinv1.SharkfinHealthCheck{Status: healthOK}
}

// ServeHTTP serves GET /v1/health (unauthenticated).
func (h *healthChecker) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	rep := h.check()
	code := http.StatusOK
	switch rep.Status {
	case healthDegraded:
		code = statusDegraded
	case healthUnhealthy:
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, code, rep)
}
