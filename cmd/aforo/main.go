// Command aforo is the Aforo booking API in Go / Gin (R1 family, L04).
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // IANA zones on every OS (venue time zones, iCal)

	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/Trysac/l04-ref-api-go-gin/internal/api"
	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/Trysac/l04-ref-api-go-gin/internal/redisx"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/webhook"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "keygen" { // aforo keygen > jwt.pem
		if err := keygen(os.Stdout); err != nil {
			slog.Error("keygen", "error", err)
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	if err := run(); err != nil {
		slog.Error("aforo stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	settings, err := config.FromEnv()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := openStore(ctx, settings)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	rds, err := redisx.Open(settings.RedisURL, settings.RedisPassword)
	if err != nil {
		return err
	}
	defer func() { _ = rds.Close() }()
	issuer, err := security.NewIssuer(settings.JWTKeyFile)
	if err != nil {
		return err
	}
	box, err := security.NewSecretBox(settings.WebhookKey)
	if err != nil {
		return err
	}
	deps := api.Deps{Settings: settings, Store: st, Redis: rds, Clock: settings.Clock(), Issuer: issuer, Box: box}
	shutdownTracing, err := tracing(ctx, settings, &deps)
	if err != nil {
		return err
	}
	defer shutdownTracing()

	dispatcher := webhook.New(&webhook.Dispatcher{Store: st, Box: box, Clock: deps.Clock, TestMode: settings.TestMode})
	deps.Wake = dispatcher.Wake
	deps.DispatcherAlive = dispatcher.Alive
	srv, err := api.New(ctx, deps)
	if err != nil {
		return err
	}
	dispatcher.Attempts = srv.Attempts()
	workerCtx, stopWorker := context.WithCancel(context.WithoutCancel(ctx))
	defer stopWorker()
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); dispatcher.Run(workerCtx) }()
	go janitor(workerCtx, st, deps.Clock)

	if settings.PprofAddr != "" { // loopback only, checked by config (sheet §9)
		go servePprof(settings.PprofAddr)
	}
	httpServer := &http.Server{
		Addr:              net.JoinHostPort(settings.Addr, settings.Port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	errs := make(chan error, 1)
	go func() {
		slog.Info("aforo listening", "addr", httpServer.Addr, "testMode", settings.TestMode,
			"db", st.Engine(), "redis", map[bool]string{true: "embedded", false: "external"}[rds.Embedded])
		errs <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	// Graceful shutdown (u248): stop accepting, drain in-flight requests, then stop the worker.
	slog.Info("draining")
	srv.Drain()
	drain, cancel := context.WithTimeout(context.Background(), settings.ShutdownTimeout)
	defer cancel()
	err = httpServer.Shutdown(drain)
	stopWorker()
	<-workerDone
	return err
}

// openStore picks the backend (ADR 0007): PostgreSQL for a postgres:// AFORO_DB_URL (shared by
// replicas; test mode reseeds it in api.New), otherwise the SQLite file, fresh in test mode.
func openStore(ctx context.Context, s config.Settings) (*store.Store, error) {
	if s.DBURL != "" {
		return store.OpenPostgres(ctx, s.DBURL, s.DBPassword)
	}
	if s.TestMode {
		return store.OpenFresh(ctx, s.DBPath) // test mode always starts from the seed
	}
	return store.Open(ctx, s.DBPath)
}

func servePprof(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	s := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := s.ListenAndServe(); err != nil {
		slog.Warn("pprof stopped", "error", err)
	}
}

// tracing wires OpenTelemetry only when OTEL_EXPORTER_OTLP_ENDPOINT is set (L01 review F1):
// otelgin spans per request, W3C traceparent in and out.
func tracing(ctx context.Context, s config.Settings, deps *api.Deps) (func(), error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if s.OTLPEndpoint == "" {
		return func() {}, nil
	}
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp))
	otel.SetTracerProvider(tp)
	deps.OTel = otelgin.Middleware("aforo-l04")
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tp.Shutdown(c)
	}, nil
}

// keygen prints a new P-256 private key (PKCS#8 PEM) for AFORO_JWT_PRIVATE_KEY_FILE.
func keygen(w io.Writer) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return pem.Encode(w, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// janitor purges expired idempotency records and refresh tokens every hour.
func janitor(ctx context.Context, st *store.Store, clock config.Clock) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := st.Purge(ctx, clock.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("purge failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
