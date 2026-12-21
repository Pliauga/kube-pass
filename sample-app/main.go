package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	defaultPort       = "8080"
	defaultAppName    = "sample-app"
	maxSlowMS         = 2000
	maxConcurrentSlow = 16
)

var latencyBuckets = []float64{0.01, 0.05, 0.1, 0.3, 0.5, 1.0, 2.5}

type routeKey struct {
	method string
	path   string
	status int
}

type metrics struct {
	mu           sync.Mutex
	requests     map[routeKey]uint64
	bucketCounts map[string][]uint64
	durationSum  map[string]float64
	durationCnt  map[string]uint64
}

func newMetrics() *metrics {
	return &metrics{
		requests:     make(map[routeKey]uint64),
		bucketCounts: make(map[string][]uint64),
		durationSum:  make(map[string]float64),
		durationCnt:  make(map[string]uint64),
	}
}

func (m *metrics) observe(method, path string, status int, dur time.Duration) {
	secs := dur.Seconds()
	m.mu.Lock()
	defer m.mu.Unlock()

	m.requests[routeKey{method: method, path: path, status: status}]++
	buckets, ok := m.bucketCounts[path]
	if !ok {
		buckets = make([]uint64, len(latencyBuckets))
		m.bucketCounts[path] = buckets
	}
	for i, bound := range latencyBuckets {
		if secs <= bound {
			buckets[i]++
		}
	}
	m.durationSum[path] += secs
	m.durationCnt[path]++
}

func (m *metrics) writePrometheus(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	m.mu.Lock()
	defer m.mu.Unlock()

	var b strings.Builder
	b.WriteString("# HELP http_requests_total Total HTTP requests handled.\n")
	b.WriteString("# TYPE http_requests_total counter\n")
	for k, v := range m.requests {
		fmt.Fprintf(&b, "http_requests_total{method=%q,path=%q,status=%q} %d\n", k.method, k.path, strconv.Itoa(k.status), v)
	}
	b.WriteString("# HELP http_request_duration_seconds HTTP request latency in seconds.\n")
	b.WriteString("# TYPE http_request_duration_seconds histogram\n")
	for path, buckets := range m.bucketCounts {
		for i, bound := range latencyBuckets {
			fmt.Fprintf(&b, "http_request_duration_seconds_bucket{path=%q,le=%q} %d\n", path, strconv.FormatFloat(bound, 'f', -1, 64), buckets[i])
		}
		fmt.Fprintf(&b, "http_request_duration_seconds_bucket{path=%q,le=\"+Inf\"} %d\n", path, m.durationCnt[path])
		fmt.Fprintf(&b, "http_request_duration_seconds_sum{path=%q} %f\n", path, m.durationSum[path])
		fmt.Fprintf(&b, "http_request_duration_seconds_count{path=%q} %d\n", path, m.durationCnt[path])
	}
	_, _ = w.Write([]byte(b.String()))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

type server struct {
	appName string
	logger  *slog.Logger
	metrics *metrics
	tracer  *tracer
	ready   atomic.Bool
	slowSem chan struct{}
}

func newServer(appName string, logger *slog.Logger) *server {
	return newServerWithTracer(appName, logger, newTracer(appName, "", "", "", logger))
}

func newServerWithTracer(appName string, logger *slog.Logger, tr *tracer) *server {
	if tr == nil {
		tr = newTracer(appName, "", "", "", logger)
	}
	s := &server{
		appName: appName,
		logger:  logger,
		metrics: newMetrics(),
		tracer:  tr,
		slowSem: make(chan struct{}, maxConcurrentSlow),
	}
	s.ready.Store(true)
	return s
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleRoot)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)
	mux.HandleFunc("GET /slow", s.handleSlow)
	mux.HandleFunc("GET /metrics", s.handleMetrics)
	return mux
}

func (s *server) handleRoot(w http.ResponseWriter, r *http.Request) {
	sb, outgoingTP := s.tracer.startSpan(r, "/")
	start := sb.start
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	rec.Header().Set(traceparentHeader, outgoingTP)
	incomingTP := ""
	if parsed, ok := parseTraceparent(r.Header.Get(traceparentHeader)); ok {
		incomingTP = formatTraceparent(parsed.traceID, parsed.spanID, parsed.flags)
	}
	resp := map[string]string{
		"service":     s.appName,
		"status":      "ok",
		"timestamp":   time.Now().UTC().Format(time.RFC3339),
		"traceparent": incomingTP,
	}
	rec.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(rec).Encode(resp); err != nil {
		s.logger.Error("encode root response", "error", err)
	}
	dur := time.Since(start)
	s.metrics.observe(r.Method, "/", rec.status, dur)
	s.tracer.finishSpan(sb, r.Method, "/", rec.status)
	s.logger.Info("request",
		"path", "/",
		"status", rec.status,
		"duration_ms", dur.Milliseconds(),
		"trace_id", sb.traceID,
		"span_id", sb.spanID,
		"traceparent", outgoingTP,
	)
}

func (s *server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (s *server) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if !s.ready.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready\n"))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready\n"))
}

func (s *server) handleSlow(w http.ResponseWriter, r *http.Request) {
	sb, outgoingTP := s.tracer.startSpan(r, "/slow")
	start := sb.start
	w.Header().Set(traceparentHeader, outgoingTP)
	select {
	case s.slowSem <- struct{}{}:
		defer func() { <-s.slowSem }()
	default:
		http.Error(w, "too many concurrent requests", http.StatusTooManyRequests)
		s.metrics.observe(r.Method, "/slow", http.StatusTooManyRequests, time.Since(start))
		s.tracer.finishSpan(sb, r.Method, "/slow", http.StatusTooManyRequests)
		return
	}
	delayMS := 350
	if raw := r.URL.Query().Get("ms"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 || parsed > maxSlowMS {
			http.Error(w, "invalid ms query param (expected 0..2000)", http.StatusBadRequest)
			s.metrics.observe(r.Method, "/slow", http.StatusBadRequest, time.Since(start))
			s.tracer.finishSpan(sb, r.Method, "/slow", http.StatusBadRequest)
			return
		}
		delayMS = parsed
	}
	select {
	case <-time.After(time.Duration(delayMS) * time.Millisecond):
	case <-r.Context().Done():
		http.Error(w, "request canceled", http.StatusRequestTimeout)
		s.metrics.observe(r.Method, "/slow", http.StatusRequestTimeout, time.Since(start))
		s.tracer.finishSpan(sb, r.Method, "/slow", http.StatusRequestTimeout)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]any{"service": s.appName, "delay_ms": delayMS}); err != nil {
		s.logger.Error("encode slow response", "error", err)
	}
	s.metrics.observe(r.Method, "/slow", http.StatusOK, time.Since(start))
	s.tracer.finishSpan(sb, r.Method, "/slow", http.StatusOK)
}

func (s *server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	s.metrics.writePrometheus(w)
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: parseLogLevel(envOrDefault("LOG_LEVEL", "info")),
	}))
	appName := envOrDefault("APP_NAME", defaultAppName)
	port := envOrDefault("PORT", defaultPort)
	serviceName := envOrDefault("OTEL_SERVICE_NAME", appName)
	tr := newTracer(
		serviceName,
		os.Getenv("OTEL_RESOURCE_ATTRIBUTES"),
		os.Getenv("OTEL_EXPORTER_OTLP_HTTP_ENDPOINT"),
		os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		logger,
	)

	srv := newServerWithTracer(appName, logger, tr)
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("starting sample-app", "app", appName, "port", port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	srv.ready.Store(false)
	logger.Info("shutting down sample-app")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown error", "error", err)
		tr.Close(shutdownCtx)
		os.Exit(1)
	}
	tr.Close(shutdownCtx)
}
