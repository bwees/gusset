// Package metrics records what an application does, for Prometheus.
package metrics

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/bwees/gusset/internal/jobs"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// The names are the stable names of OpenTelemetry, so a later change to OpenTelemetry keeps the dashboards.
const (
	requestDuration = "http_server_request_duration_seconds"
	jobDuration     = "gusset_job_duration_seconds"
	liveConnections = "gusset_live_connections"
	liveSlow        = "gusset_live_slow_clients_total"
	noRoute         = "none"

	path        = "/metrics"
	readTimeout = 5 * time.Second
)

type Metrics struct {
	// Registry takes the metrics of the application itself.
	Registry *prometheus.Registry
	requests *prometheus.HistogramVec
	jobs     *prometheus.HistogramVec
	slow     prometheus.Counter
}

// New makes a registry of its own, because one process can have more than one application, as in tests.
func New() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		requests: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: requestDuration, Help: "Time of a request.", Buckets: prometheus.DefBuckets},
			[]string{"http_request_method", "http_route", "http_response_status_code"}),
		jobs: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: jobDuration, Help: "Time of one attempt.", Buckets: []float64{.01, .1, 1, 10, 60, 600, 3600}},
			[]string{"handler", "result"}),
		slow: prometheus.NewCounter(prometheus.CounterOpts{Name: liveSlow, Help: "Live connections that closed because the client was too slow."}),
	}
	m.Registry.MustRegister(m.requests, m.jobs, m.slow, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

// Job records one attempt.
func (m *Metrics) Job(handler string, r jobs.Result, took time.Duration) {
	m.jobs.WithLabelValues(handler, string(r)).Observe(took.Seconds())
}

// WatchJobs reads the waiting jobs each time that Prometheus asks.
func (m *Metrics) WatchJobs(engine func() jobs.Engine) { m.Registry.MustRegister(waiting{engine}) }

// WatchLive reads the number of live connections each time that Prometheus asks.
func (m *Metrics) WatchLive(connections func() int) {
	m.Registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: liveConnections, Help: "Browsers that are connected now."},
		func() float64 { return float64(connections()) }))
}

// SlowClient records a live connection that closed because its client was too slow.
func (m *Metrics) SlowClient() { m.slow.Inc() }

var (
	jobsWaiting = prometheus.NewDesc("gusset_jobs_waiting", "Jobs that wait now.", []string{"handler"}, nil)
	jobsOldest  = prometheus.NewDesc("gusset_jobs_oldest_seconds", "How long the oldest job waits.", []string{"handler"}, nil)
)

type waiting struct{ engine func() jobs.Engine }

func (w waiting) Describe(out chan<- *prometheus.Desc) { out <- jobsWaiting; out <- jobsOldest }

func (w waiting) Collect(out chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	list, err := w.engine().Waiting(ctx)
	if err != nil {
		out <- prometheus.NewInvalidMetric(jobsWaiting, err)
		return
	}
	for _, j := range list {
		out <- prometheus.MustNewConstMetric(jobsWaiting, prometheus.GaugeValue, float64(j.Number), j.Handler)
		out <- prometheus.MustNewConstMetric(jobsOldest, prometheus.GaugeValue, j.Oldest.Seconds(), j.Handler)
	}
}

// Server answers Prometheus on its own port. Without an address, it does nothing.
type Server struct {
	http    *http.Server
	address string
}

func (m *Metrics) NewServer(address string) *Server {
	mux := http.NewServeMux()
	// A failed collector must not hide the other metrics.
	mux.Handle("GET "+path, promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError}))
	return &Server{&http.Server{Handler: mux, ReadHeaderTimeout: readTimeout}, address}
}

func (s *Server) Start(ctx context.Context) error {
	if s.address == "" {
		return nil
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", s.address)
	if err != nil {
		return fmt.Errorf("METRICS_ADDRESS: %w", err)
	}
	slog.InfoContext(ctx, "metrics", "address", listener.Addr().String()+path)
	go func() {
		if err := s.http.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("the server for metrics stopped", "error", err)
		}
	}()
	return nil
}

func (s *Server) Stop(ctx context.Context) error { return s.http.Shutdown(ctx) }

// Request records one request. route is the pattern, or empty for an unknown path.
func (m *Metrics) Request(method, route string, status int, took time.Duration) {
	m.requests.WithLabelValues(method, cmp.Or(route, noRoute), strconv.Itoa(status)).Observe(took.Seconds())
}
