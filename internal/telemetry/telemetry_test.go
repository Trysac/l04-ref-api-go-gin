package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestSpanNameUsesTheSqlcQueryName(t *testing.T) {
	ctx := context.Background()
	cases := map[string]string{
		"-- name: GetEventForUpdate :one\nSELECT * FROM events WHERE id = $1 FOR UPDATE": "GetEventForUpdate",
		"\n  -- name: ListAudit :many\nSELECT 1":                                         "ListAudit",
		"begin isolation level read committed":                                           "BEGIN",
		"TRUNCATE TABLE users, events":                                                   "TRUNCATE",
		"-- a plain comment\nselect 1":                                                   "SELECT",
		"-- name: \nselect 1":                                                            "SELECT",
	}
	for stmt, want := range cases {
		require.Equal(t, want, SpanName(ctx, stmt), stmt)
	}
}

// Without an endpoint nothing starts: no HTTP middleware, no SQL tracer, no Redis hook (the
// replicas logged a failed export every 5 s when the exporter ran without a collector).
func TestSetupWithoutEndpointStartsNothing(t *testing.T) {
	tr, err := Setup(context.Background(), "")
	require.NoError(t, err)
	require.False(t, tr.Enabled())
	require.Nil(t, tr.HTTP)
	require.Nil(t, tr.SQL)
	require.NoError(t, tr.Redis(redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})))
	tr.Shutdown()
}

func TestSetupWithEndpointBuildsAnExporter(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	tr, err := Setup(context.Background(), "http://127.0.0.1:1")
	require.NoError(t, err)
	require.True(t, tr.Enabled())
	require.NotNil(t, tr.SQL)
	tr.Shutdown() // flushes an empty batch; must not hang on the unreachable collector
}

// A request produces a server span, its SQL statements and Redis commands become children of it,
// and a statement outside any request (the outbox poll) produces no span.
func TestRequestSpansHaveSQLAndRedisChildren(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	tr := newTracing(tp, func() { _ = tp.Shutdown(context.Background()) })

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	require.NoError(t, tr.Redis(rdb))

	stmt := "-- name: GetEventForUpdate :one\nSELECT 1"
	gin.SetMode(gin.TestMode)
	g := gin.New()
	g.Use(tr.HTTP)
	g.GET("/x", func(c *gin.Context) {
		ctx := tr.SQL.TraceQueryStart(c.Request.Context(), nil, pgx.TraceQueryStartData{SQL: stmt})
		tr.SQL.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})
		require.NoError(t, rdb.Incr(c.Request.Context(), "k").Err())
		c.Status(http.StatusNoContent)
	})
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	require.Equal(t, http.StatusNoContent, w.Code)

	// outside a request: no parent, no span
	ctx := tr.SQL.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: stmt})
	tr.SQL.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})

	byName := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range rec.Ended() {
		byName[s.Name()] = s
	}
	server, ok := byName["GET /x"]
	require.True(t, ok, "server span missing: %v", names(rec.Ended()))
	sql, ok := byName["GetEventForUpdate"]
	require.True(t, ok, "SQL span missing: %v", names(rec.Ended()))
	require.Equal(t, server.SpanContext().SpanID(), sql.Parent().SpanID())
	require.Equal(t, server.SpanContext().TraceID(), sql.SpanContext().TraceID())
	incr, ok := byName["incr"]
	require.True(t, ok, "Redis span missing: %v", names(rec.Ended()))
	require.Equal(t, server.SpanContext().TraceID(), incr.SpanContext().TraceID())
	for _, a := range incr.Attributes() {
		require.NotEqual(t, "db.statement", string(a.Key), "Redis arguments must stay out of spans")
	}
	count := 0
	for _, s := range rec.Ended() {
		if s.Name() == "GetEventForUpdate" {
			count++
		}
	}
	require.Equal(t, 1, count, "the statement outside a request must not be traced")
	tr.Shutdown()
}

func names(spans []sdktrace.ReadOnlySpan) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		out = append(out, s.Name())
	}
	return out
}

func TestProbesAreNotTraced(t *testing.T) {
	for path, want := range map[string]bool{"/readyz": false, "/healthz": false, "/metrics": false, "/api/v1/orgs": true} {
		require.Equal(t, want, Traced(httptest.NewRequest("GET", path, nil)), path)
	}
}
