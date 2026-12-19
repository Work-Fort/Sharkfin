// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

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

// healthCheck is one component's result.
type healthCheck struct {
	Status    string   `json:"status"`
	LatencyMS *float64 `json:"latency_ms,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// healthReport is the body of GET /v1/health.
type healthReport struct {
	Status  string                 `json:"status"`
	Version string                 `json:"version,omitempty"`
	Checks  map[string]healthCheck `json:"checks"`
}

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

func (h *healthChecker) check() healthReport {
	rep := healthReport{Status: healthOK, Version: h.version, Checks: map[string]healthCheck{}}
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

func (h *healthChecker) checkDatabase() healthCheck {
	ctx, cancel := context.WithTimeout(context.Background(), dbPingTimeout)
	defer cancel()
	start := time.Now()
	err := h.store.Ping(ctx)
	elapsed := time.Since(start)
	h.dbPing.Observe(elapsed.Seconds())
	ms := float64(elapsed.Microseconds()) / 1000
	if err != nil {
		return healthCheck{Status: healthUnhealthy, LatencyMS: &ms, Error: err.Error()}
	}
	return healthCheck{Status: healthOK, LatencyMS: &ms}
}

func (h *healthChecker) checkWebSocket() healthCheck {
	if h.hub.Closed() {
		return healthCheck{Status: healthUnhealthy, Error: "the WebSocket hub is shut down"}
	}
	return healthCheck{Status: healthOK, Detail: fmt.Sprintf("%d connections", h.hub.ClientCount())}
}

// checkHive never reports unhealthy: a Hive outage must not take Sharkfin out
// of rotation.
func checkHive(st teams.Health) healthCheck {
	switch {
	case st.LastPollErr != nil:
		c := healthCheck{Status: healthDegraded, Error: st.LastPollErr.Error()}
		if st.Usable != nil {
			c.Detail = st.Usable.Error()
		} else {
			c.Detail = "using the saved team list"
		}
		return c
	case st.Usable != nil:
		return healthCheck{Status: healthDegraded, Error: st.Usable.Error()}
	}
	c := healthCheck{Status: healthOK}
	if !st.LastPollAt.IsZero() {
		c.Detail = "last sync " + st.LastPollAt.UTC().Format(time.RFC3339)
	}
	return c
}

// checkNotifications never reports unhealthy: a failing receiver is not ours.
func (h *healthChecker) checkNotifications() healthCheck {
	last := h.metrics.lastNotificationError()
	if !last.IsZero() && time.Since(last) < notificationErrorWindow {
		return healthCheck{Status: healthDegraded, Error: "delivery failed at " + last.UTC().Format(time.RFC3339)}
	}
	return healthCheck{Status: healthOK}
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(rep)
}
