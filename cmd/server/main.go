// Command server runs SettleState Core's static Go binary with embedded web SPA.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"path"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	httpadapter "settlestate-core/internal/adapters/http"
	"settlestate-core/internal/adapters/postgres"
	"settlestate-core/internal/app"
	"settlestate-core/internal/config"
)

//go:embed all:dist
var embeddedWebFS embed.FS

const (
	serviceVersion                                      = "0.1.0"
	readHeaderTimeout, readTimeout, writeTimeout        = 5 * time.Second, 15 * time.Second, 30 * time.Second
	idleTimeout, readinessTimeout, shutdownTimeout      = 60 * time.Second, 2 * time.Second, 15 * time.Second
	healthTimeout, maxHeaderBytes, idRandomBytes        = 2 * time.Second, 1 << 20, 12
	cspHeaderValue                                      = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'"
	promHeader                                          = "text/plain; version=0.0.4; charset=utf-8"
	metricsFormat                                       = "# HELP settlestate_http_requests_total Total HTTP requests handled.\n# TYPE settlestate_http_requests_total counter\nsettlestate_http_requests_total %d\n# HELP settlestate_http_requests_by_class_total Total HTTP requests by bounded route class.\n# TYPE settlestate_http_requests_by_class_total counter\nsettlestate_http_requests_by_class_total{class=\"ops\"} %d\nsettlestate_http_requests_by_class_total{class=\"api\"} %d\nsettlestate_http_requests_by_class_total{class=\"spa\"} %d\n# HELP settlestate_http_errors_4xx_total Total 4xx HTTP responses.\n# TYPE settlestate_http_errors_4xx_total counter\nsettlestate_http_errors_4xx_total %d\n# HELP settlestate_http_errors_5xx_total Total 5xx HTTP responses.\n# TYPE settlestate_http_errors_5xx_total counter\nsettlestate_http_errors_5xx_total %d\n# HELP settlestate_db_pool_connections PostgreSQL pool connection counts.\n# TYPE settlestate_db_pool_connections gauge\nsettlestate_db_pool_connections{state=\"acquired\"} %d\nsettlestate_db_pool_connections{state=\"idle\"} %d\nsettlestate_db_pool_connections{state=\"total\"} %d\nsettlestate_db_pool_connections{state=\"max\"} %d\n# HELP settlestate_ready Readiness status (1=ready, 0=not ready).\n# TYPE settlestate_ready gauge\nsettlestate_ready %d\n# HELP settlestate_build_info Static build metadata.\n# TYPE settlestate_build_info gauge\nsettlestate_build_info{version=\"%s\"} 1\n"
)

type (
	systemClock struct{}
	cryptoIDGen struct{}
	runtimeFlags struct{ mc, sr bool }
	failClosedAPIKeyStore struct{}
	statusWriter struct{ http.ResponseWriter; status int }
	readinessState struct{ pool *pgxpool.Pool; draining atomic.Bool }
	serverMetrics struct{ total, err4xx, err5xx, ops, api, spa atomic.Int64; pool *pgxpool.Pool; ready *readinessState }
)

func (systemClock) NowUTC() time.Time            { return time.Now().UTC() }
func (f runtimeFlags) MakerCheckerEnabled() bool { return f.mc }
func (f runtimeFlags) ShadowReplayEnabled() bool { return f.sr }
func (s *statusWriter) WriteHeader(code int)     { s.status = code; s.ResponseWriter.WriteHeader(code) }
func (failClosedAPIKeyStore) LookupByHash(context.Context, string) (httpadapter.APIKeyPrincipal, bool, error) {
	return httpadapter.APIKeyPrincipal{}, false, nil
}
func (cryptoIDGen) NewID(prefix string) string {
	var buf [idRandomBytes]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return prefix + "_fallback"
	}
	return prefix + "_" + hex.EncodeToString(buf[:])
}
func (r *readinessState) CheckReady(ctx context.Context) error {
	if r.draining.Load() || r.pool == nil {
		return errors.New("service draining or database unavailable")
	}
	checkCtx, cancel := context.WithTimeout(ctx, readinessTimeout)
	defer cancel()
	return postgres.CheckReadiness(checkCtx, r.pool)
}
func (m *serverMetrics) record(class string, status int) {
	m.total.Add(1)
	if status >= 500 { m.err5xx.Add(1) } else if status >= 400 { m.err4xx.Add(1) }
	if class == "ops" { m.ops.Add(1) } else if class == "api" { m.api.Add(1) } else { m.spa.Add(1) }
}
func (m *serverMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var acquired, idle, total, maxConns int32
	if m.pool != nil { st := m.pool.Stat(); acquired, idle, total, maxConns = st.AcquiredConns(), st.IdleConns(), st.TotalConns(), st.MaxConns() }
	readyVal := 0
	if m.ready != nil && m.ready.CheckReady(r.Context()) == nil { readyVal = 1 }
	h := w.Header(); h.Set("Content-Type", promHeader); h.Set("X-Content-Type-Options", "nosniff"); h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, metricsFormat, m.total.Load(), m.ops.Load(), m.api.Load(), m.spa.Load(), m.err4xx.Load(), m.err5xx.Load(), acquired, idle, total, maxConns, readyVal, serviceVersion)
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" { os.Exit(runHealthcheck()) }
	if err := run(); err != nil { slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("server_fatal", "error", err.Error()); os.Exit(1) }
}
func runHealthcheck() int {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" { port = fmt.Sprintf("%d", config.DefaultPort) }
	resp, err := (&http.Client{Timeout: healthTimeout}).Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil { return 1 }
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK { return 0 }
	return 1
}
func run() error {
	cfg, err := config.LoadFromEnv()
	if err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: toSlogLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)
	logger.Info("server_config_loaded", "config", cfg, "version", serviceVersion)
	if cfg.OTLPEndpoint != "" {
		logger.Info("otel_exporter_deferred", "endpoint", cfg.OTLPEndpoint)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DatabaseURL: cfg.DatabaseURL.Reveal()})
	if err != nil {
		return errors.New("database initialization failed")
	}
	defer pool.Close()
	handler, ready, err := buildHandler(cfg, pool, logger)
	if err != nil {
		return err
	}
	return serveWithGracefulShutdown(ctx, fmt.Sprintf("0.0.0.0:%d", cfg.Port), handler, ready, logger)
}
func buildHandler(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) (http.Handler, *readinessState, error) {
	deps, flags := postgres.NewRepositories(pool), runtimeFlags{mc: cfg.Flags.MakerChecker, sr: cfg.Flags.ShadowReplay}
	deps.Clock, deps.IDs, deps.Flags = systemClock{}, cryptoIDGen{}, flags
	svc, err := app.NewService(deps)
	if err != nil {
		return nil, nil, err
	}
	ready, authCfg := &readinessState{pool: pool}, httpadapter.AuthConfig{Mode: cfg.AuthMode, Pepper: cfg.APIKeyPepper}
	metrics := &serverMetrics{pool: pool, ready: ready}
	if cfg.AuthMode == config.AuthModeAPIKey {
		authCfg.Keys = failClosedAPIKeyStore{}
		logger.Warn("auth_store_fail_closed", "auth_mode", string(cfg.AuthMode))
	}
	api, err := httpadapter.NewRouter(httpadapter.Deps{Service: svc, Batches: deps.Batches, Readiness: ready, MetricsHandler: metrics, Auth: authCfg, Flags: flags, Logger: logger})
	if err != nil {
		return nil, nil, err
	}
	spa, err := newSPAHandler(embeddedWebFS)
	if err != nil {
		return nil, nil, err
	}
	return wrapTopLevel(api, spa, metrics), ready, nil
}
func wrapTopLevel(api, spa http.Handler, m *serverMetrics) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, rec, class, target := r.URL.Path, &statusWriter{ResponseWriter: w, status: http.StatusOK}, "spa", spa
		if p == "/healthz" || p == "/readyz" || p == "/metrics" {
			class, target = "ops", api
		} else if p == "/v1" || strings.HasPrefix(p, "/v1/") {
			class, target = "api", api
		}
		target.ServeHTTP(rec, r)
		m.record(class, rec.status)
	})
}
func newSPAHandler(rawFS embed.FS) (http.Handler, error) {
	sub, err := fs.Sub(rawFS, "dist")
	if err != nil {
		return nil, fmt.Errorf("embedded web dist missing: %w", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if serveEmbeddedFile(w, r, sub, clean) || (!strings.Contains(path.Base(clean), ".") && serveEmbeddedFile(w, r, sub, "index.html")) {
			return
		}
		http.NotFound(w, r)
	}), nil
}
func serveEmbeddedFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		return false
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return false
	}
	ct, cache := mime.TypeByExtension(path.Ext(name)), "public, max-age=3600"
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	if name == "index.html" {
		cache = "no-cache"
	}
	h := w.Header()
	h.Set("Content-Type", ct); h.Set("X-Content-Type-Options", "nosniff"); h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer"); h.Set("Content-Security-Policy", cspHeaderValue); h.Set("Cache-Control", cache)
	http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(data))
	return true
}
func serveWithGracefulShutdown(ctx context.Context, addr string, h http.Handler, ready *readinessState, logger *slog.Logger) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout, MaxHeaderBytes: maxHeaderBytes}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("server_listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		ready.draining.Store(true)
		logger.Info("server_shutdown_started", "drain_timeout_seconds", int(shutdownTimeout.Seconds()))
		shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			logger.Error("server_shutdown_error", "error", err.Error())
			return err
		}
		logger.Info("server_shutdown_complete")
		return nil
	}
}
func toSlogLevel(lvl config.LogLevel) slog.Level {
	if lvl == config.LogLevelDebug { return slog.LevelDebug }
	if lvl == config.LogLevelWarn { return slog.LevelWarn }
	if lvl == config.LogLevelError { return slog.LevelError }
	return slog.LevelInfo
}
