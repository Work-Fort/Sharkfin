// SPDX-License-Identifier: Apache-2.0
package daemon

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Message transports counted by sharkfin_messages_total.
const (
	transportWS      = "ws"
	transportREST    = "rest"
	transportMCP     = "mcp"
	transportWebhook = "webhook"
)

// Notification sinks counted by sharkfin_notification_errors_total.
const (
	sinkGlobalWebhook   = "global_webhook"
	sinkIdentityWebhook = "identity_webhook"
	sinkPush            = "push"
)

// Metrics holds one Server's Prometheus collectors in their own registry, so
// several servers in one process (tests) never touch the global registry.
// A nil *Metrics is valid and records nothing.
type Metrics struct {
	registry    *prometheus.Registry
	messages    *prometheus.CounterVec
	wsDrops     prometheus.Counter
	notifErrors *prometheus.CounterVec

	// lastNotifErr is the UnixNano time of the latest notification error.
	lastNotifErr atomic.Int64
}

func newMetrics(version string) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		messages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sharkfin_messages_total",
			Help: "Messages posted, by the transport they arrived on.",
		}, []string{"transport"}),
		wsDrops: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "sharkfin_ws_send_drops_total",
			Help: "WebSocket events dropped because a client's send buffer was full.",
		}),
		notifErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sharkfin_notification_errors_total",
			Help: "Failed outbound notification deliveries, by sink.",
		}, []string{"sink"}),
	}
	for _, t := range []string{transportWS, transportREST, transportMCP, transportWebhook} {
		m.messages.WithLabelValues(t)
	}
	for _, s := range []string{sinkGlobalWebhook, sinkIdentityWebhook, sinkPush} {
		m.notifErrors.WithLabelValues(s)
	}
	buildInfo := prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "sharkfin_build_info",
		Help:        "Always 1; the version label carries the running build.",
		ConstLabels: prometheus.Labels{"version": version},
	})
	buildInfo.Set(1)
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo, m.messages, m.wsDrops, m.notifErrors,
	)
	return m
}

// RecordMessage counts one posted message.
func (m *Metrics) RecordMessage(transport string) {
	if m == nil {
		return
	}
	m.messages.WithLabelValues(transport).Inc()
}

// RecordWSDrop counts one event dropped for a slow WebSocket client.
func (m *Metrics) RecordWSDrop() {
	if m == nil {
		return
	}
	m.wsDrops.Inc()
}

// RecordNotificationError counts one failed delivery to sink.
func (m *Metrics) RecordNotificationError(sink string) {
	if m == nil {
		return
	}
	m.notifErrors.WithLabelValues(sink).Inc()
	m.lastNotifErr.Store(time.Now().UnixNano())
}

// lastNotificationError returns the time of the latest delivery error, or the
// zero time when there was none.
func (m *Metrics) lastNotificationError() time.Time {
	if m == nil {
		return time.Time{}
	}
	ns := m.lastNotifErr.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

func (m *Metrics) handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{Registry: m.registry})
}

// scrapeCollector reports gauges that are computed at scrape time: it runs the
// health checks (including a bounded database ping), so sharkfin_database_up
// is fresh even when nothing probes /v1/health.
type scrapeCollector struct {
	health *healthChecker
	hub    *Hub

	dbUp         *prometheus.Desc
	healthStatus *prometheus.Desc
	wsConns      *prometheus.Desc
	presence     *prometheus.Desc
	dbPing       prometheus.Histogram
}

func newScrapeCollector(health *healthChecker, hub *Hub, dbPing prometheus.Histogram) *scrapeCollector {
	return &scrapeCollector{
		health: health,
		hub:    hub,
		dbUp: prometheus.NewDesc("sharkfin_database_up",
			"1 when the database answered the latest ping, else 0.", nil, nil),
		healthStatus: prometheus.NewDesc("sharkfin_health_status",
			"1 for the current overall health status, 0 for the others.", []string{"status"}, nil),
		wsConns: prometheus.NewDesc("sharkfin_ws_connections",
			"Open /ws connections, by identity type.", []string{"type"}, nil),
		presence: prometheus.NewDesc("sharkfin_presence_connections",
			"Open /presence connections.", nil, nil),
		dbPing: dbPing,
	}
}

func (c *scrapeCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.dbUp
	ch <- c.healthStatus
	ch <- c.wsConns
	ch <- c.presence
	c.dbPing.Describe(ch)
}

func (c *scrapeCollector) Collect(ch chan<- prometheus.Metric) {
	rep := c.health.check()
	up := 0.0
	if rep.Checks["database"].Status == healthOK {
		up = 1
	}
	ch <- prometheus.MustNewConstMetric(c.dbUp, prometheus.GaugeValue, up)
	for _, s := range []string{healthOK, healthDegraded, healthUnhealthy} {
		v := 0.0
		if rep.Status == s {
			v = 1
		}
		ch <- prometheus.MustNewConstMetric(c.healthStatus, prometheus.GaugeValue, v, s)
	}
	byType, presence := c.hub.connectionCounts()
	for _, t := range []string{"user", "agent", "service"} {
		ch <- prometheus.MustNewConstMetric(c.wsConns, prometheus.GaugeValue, float64(byType[t]), t)
	}
	ch <- prometheus.MustNewConstMetric(c.presence, prometheus.GaugeValue, float64(presence))
	c.dbPing.Collect(ch)
}
