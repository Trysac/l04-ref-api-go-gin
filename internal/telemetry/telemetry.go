// Package telemetry wires OpenTelemetry tracing (ADR 0009): HTTP server spans (otelgin), one
// span per SQL statement on PostgreSQL (otelpgx) and one per Redis command (redisotel), so a slow
// query or a slow rate-limit round trip shows up inside the request that waited for it.
//
// Nothing is started without an OTLP endpoint: no exporter, no batcher goroutine, no hooks on the
// pgx pool or the Redis client. With an endpoint, the exporter reads the standard OTEL_* variables.
package telemetry

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Service is the instrumentation name of the HTTP spans.
const Service = "aforo-l04"

// Tracing is what the process needs from the tracing setup. The zero value means "off".
type Tracing struct {
	// HTTP is the otelgin middleware (nil when off).
	HTTP gin.HandlerFunc
	// SQL is the pgx tracer for the PostgreSQL pool (nil when off).
	SQL pgx.QueryTracer
	// Shutdown flushes the spans still in the batcher (no-op when off).
	Shutdown func()
	provider trace.TracerProvider
}

// Enabled reports whether spans are exported.
func (t Tracing) Enabled() bool { return t.HTTP != nil }

// Setup installs the W3C propagators and, when endpoint is not empty, an OTLP/HTTP exporter
// behind a batcher. With an empty endpoint nothing else starts (the replicas used to log a failed
// export every 5 s in the default compose profile, where no collector runs).
func Setup(ctx context.Context, endpoint string) (Tracing, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if endpoint == "" {
		return Tracing{Shutdown: func() {}}, nil
	}
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return Tracing{}, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp))
	otel.SetTracerProvider(tp)
	return newTracing(tp, func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tp.Shutdown(c)
	}), nil
}

func newTracing(tp trace.TracerProvider, shutdown func()) Tracing {
	return Tracing{
		HTTP: otelgin.Middleware(Service, otelgin.WithTracerProvider(tp), otelgin.WithFilter(Traced)),
		// otelpgx starts a span only under a recording parent (a request), so the webhook worker's
		// outbox poll (every 250 ms per replica) adds no root spans. Pool acquires are traced too:
		// a full pool shows up as time before the first query of a request.
		SQL: otelpgx.NewTracer(
			otelpgx.WithTracerProvider(tp),
			otelpgx.WithSpanNameCtxFunc(SpanName),
		),
		Shutdown: shutdown,
		provider: tp,
	}
}

// Redis adds one span per command (and pipeline) to the client; a no-op when tracing is off.
// Command arguments are left out of the spans: rate-limit keys carry user and client ids.
func (t Tracing) Redis(c redis.UniversalClient) error {
	if !t.Enabled() {
		return nil
	}
	return redisotel.InstrumentTracing(c, redisotel.WithTracerProvider(t.provider), redisotel.WithDBStatement(false))
}

// SpanName names a SQL span after the sqlc query ("-- name: GetEventForUpdate :one" gives
// "GetEventForUpdate"), and anything else after its first keyword (BEGIN, COMMIT, TRUNCATE).
func SpanName(ctx context.Context, stmt string) string {
	const marker = "-- name: "
	if rest, ok := strings.CutPrefix(strings.TrimLeft(stmt, " \t\r\n"), marker); ok {
		line, _, _ := strings.Cut(rest, "\n")
		if fields := strings.Fields(line); len(fields) > 0 {
			return fields[0]
		}
	}
	return otelpgx.SQLOperationName(ctx, stmt)
}

// Traced reports whether a request gets a trace: not the probes and the scrape, which the edge,
// the image's HEALTHCHECK and Prometheus call every few seconds on every replica and which would
// otherwise fill Jaeger with GET /readyz.
func Traced(r *http.Request) bool {
	switch r.URL.Path {
	case "/healthz", "/readyz", "/metrics":
		return false
	}
	return true
}
