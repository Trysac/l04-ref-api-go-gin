package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.opentelemetry.io/otel/trace"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/redisx"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
)

// MaxBody is the request body limit (spec §3.5): larger bodies answer 413.
const MaxBody = 64 * 1024

// Version is set by the build (-ldflags "-X .../api.Version=...").
var Version = "dev"

// Deps are the collaborators of the server.
type Deps struct {
	Settings config.Settings
	Store    *store.Store
	Redis    *redisx.Redis
	Clock    config.Clock
	Issuer   *security.Issuer
	Box      *security.SecretBox
	Resolve  security.Resolver
	// Wake nudges the webhook dispatcher after a commit that created deliveries.
	Wake func()
	// OTel adds the otelgin middleware when tracing is configured.
	OTel gin.HandlerFunc
	// DispatcherAlive reports the outbox worker (readiness); nil means "not running here".
	DispatcherAlive func() bool
}

// Server holds the use cases and the HTTP adapter.
type Server struct {
	Deps
	cat      *catalog
	val      *validator
	signer   *security.Signer
	seed     *contract.Seed
	seedHash string
	openapi  []byte
	metrics  *metrics
	routes   []route
	draining atomic.Bool
}

// Drain makes /readyz answer 503 so load balancers stop routing before the shutdown drains.
func (s *Server) Drain() { s.draining.Store(true) }

// New builds the server and loads the seed in test mode.
func New(ctx context.Context, d Deps) (*Server, error) {
	cat, err := newCatalog()
	if err != nil {
		return nil, err
	}
	val, err := newValidator()
	if err != nil {
		return nil, err
	}
	signer, err := security.NewSigner(d.Settings.SigningKey())
	if err != nil {
		return nil, err
	}
	seed, err := contract.LoadSeed()
	if err != nil {
		return nil, err
	}
	openapi, err := contract.OpenAPIJSON()
	if err != nil {
		return nil, err
	}
	// Hashed once: test users and seed users all share it (the race asks for 300+ users).
	seedHash, err := security.HashPassword(seed.Defaults.Password)
	if err != nil {
		return nil, err
	}
	if d.Wake == nil {
		d.Wake = func() {}
	}
	if d.Resolve == nil {
		d.Resolve = security.DefaultResolver
	}
	s := &Server{Deps: d, cat: cat, val: val, signer: signer, seed: seed, seedHash: seedHash, openapi: openapi}
	s.metrics = newMetrics(s)
	if d.Settings.TestMode {
		if err := s.seedAtStart(ctx); err != nil {
			return nil, fmt.Errorf("seed: %w", err)
		}
	}
	return s, nil
}

// seedAtStart loads the seed when test mode starts. A PostgreSQL store is shared by the replicas:
// one that restarts must not wipe the data the other is serving (E024), so it seeds only an empty
// database; POST /__test__/reset still reseeds on demand.
func (s *Server) seedAtStart(ctx context.Context) error {
	need, err := s.needsSeed(ctx, s.Store.Engine() == "postgres")
	if err != nil || !need {
		return err
	}
	return s.resetAll(ctx)
}

// needsSeed: a private store always starts from the seed; a shared one only when it is empty.
func (s *Server) needsSeed(ctx context.Context, shared bool) (bool, error) {
	if !shared {
		return true, nil
	}
	counts, err := s.Store.R.Counts(ctx)
	if err != nil {
		return false, err
	}
	if counts.Organizations > 0 {
		slog.Info("test mode: shared database already seeded; not resetting it")
		return false, nil
	}
	return true, nil
}

func (s *Server) now() time.Time { return s.Clock.Now() }

// ---------------------------------------------------------------- request and reply

type req struct {
	g       *gin.Context
	traceID string
	userID  string
	path    string
	lang    string
	ip      string
	query   map[string]string
	body    []byte
	data    any
	parsed  bool
}

func (r *req) ctx() context.Context { return r.g.Request.Context() }

func (r *req) header(name string) (string, bool) {
	v := r.g.Request.Header.Values(name)
	if len(v) == 0 {
		return "", false
	}
	return strings.Join(v, ", "), true
}

// json parses the body or answers 400 malformed-request (spec §3.1 step 4).
func (r *req) json() (any, error) {
	if !r.parsed {
		v, err := jsonschema.UnmarshalJSON(bytes.NewReader(r.body))
		if err != nil {
			return nil, &Problem{Code: "malformed-request", Detail: "Body is not valid JSON"}
		}
		r.data, r.parsed = v, true
	}
	return r.data, nil
}

// validated is the body checked against a component schema (422 validation-failed).
func (s *Server) validated(r *req, schema string) (obj, error) {
	v, err := r.json()
	if err != nil {
		return nil, err
	}
	errs, err := s.val.errors(schema, v)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return nil, &Problem{Code: "validation-failed", Errors: errs}
	}
	m, _ := v.(map[string]any)
	return obj(m), nil
}

type reply struct {
	status  int
	body    any
	raw     []byte
	media   string
	headers map[string]string
}

func ok(status int, body any, headers ...string) *reply {
	r := &reply{status: status, body: body, headers: map[string]string{}}
	for i := 0; i+1 < len(headers); i += 2 {
		r.headers[headers[i]] = headers[i+1]
	}
	return r
}

func (s *Server) problemReply(p *Problem, r *req) *reply {
	h := map[string]string{"Content-Language": r.lang}
	for k, v := range p.Headers {
		h[k] = v
	}
	status := s.cat.status(p.Code)
	if status == http.StatusUnauthorized {
		h["WWW-Authenticate"] = "Bearer"
	}
	return &reply{status: status, raw: s.cat.render(p, r.lang, r.path, r.traceID),
		media: "application/problem+json", headers: h}
}

func requestID(h string) string {
	if n := len(h); n >= 1 && n <= 128 {
		printable := true
		for _, c := range h {
			if c < 0x20 || c > 0x7e {
				printable = false
				break
			}
		}
		if printable {
			return h
		}
	}
	return security.RandomHex(16)[:8] + "-" + security.RandomHex(12)
}

var traceparentRe = regexp.MustCompile(`^[0-9a-f]{2}-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$`)

func traceID(g *gin.Context) string {
	if sc := trace.SpanContextFromContext(g.Request.Context()); sc.HasTraceID() {
		return sc.TraceID().String()
	}
	if m := traceparentRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(g.GetHeader("traceparent")))); m != nil && m[1] != strings.Repeat("0", 32) {
		return m[1]
	}
	return security.RandomHex(16)
}

func (s *Server) clientIP(g *gin.Context) string {
	peer, _, err := net.SplitHostPort(g.Request.RemoteAddr)
	if err != nil {
		peer = g.Request.RemoteAddr
	}
	xff := g.GetHeader("X-Forwarded-For")
	if !s.Settings.TrustedProxies[peer] || xff == "" {
		return peer
	}
	hops := strings.Split(xff, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		if net.ParseIP(hop) == nil {
			return peer
		}
		if !s.Settings.TrustedProxies[hop] {
			return hop
		}
	}
	return peer
}

func (s *Server) newReq(g *gin.Context) *req {
	q := map[string]string{}
	for k, v := range g.Request.URL.Query() {
		if len(v) > 0 {
			q[k] = v[len(v)-1]
		}
	}
	return &req{
		g: g, traceID: traceID(g), path: g.Request.URL.Path, query: q,
		lang: negotiate(g.GetHeader("Accept-Language")), ip: s.clientIP(g),
	}
}

func (s *Server) write(g *gin.Context, r *req, rep *reply, started time.Time) {
	h := g.Writer.Header() // X-Request-Id and nosniff are set by the global middleware
	h.Set("traceparent", "00-"+r.traceID+"-"+security.RandomHex(8)+"-01")
	for k, v := range rep.headers {
		h.Set(k, v)
	}
	s.metrics.observe(g.Request.Method, g.FullPath(), rep.status, time.Since(started))
	if rep.status == http.StatusNoContent || rep.status == http.StatusNotModified {
		g.Status(rep.status)
		g.Writer.WriteHeaderNow()
		return
	}
	body := rep.raw
	media := rep.media
	if body == nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(rep.body)
		body = bytes.TrimRight(buf.Bytes(), "\n")
		if media == "" {
			media = "application/json"
		}
	}
	g.Data(rep.status, media, body)
}

// ---------------------------------------------------------------- operations

type handler func(s *Server, r *req) (*reply, error)

type route struct {
	method  string
	path    string // gin syntax
	h       handler
	auth    bool
	ipLimit string
	// userLimit is an extra per-user policy after `user` (spec 2.0 §3.5: `invite` on addMember).
	userLimit string
	testOnly  bool
	re        *regexp.Regexp
}

// endpoint applies the order of the oracle and spec §3.1/§3.5: 413, test-only 404, per-IP
// limit, 401, per-user limit, then the use case (404 → 403 → 400 → 422 → 428/412 → 409).
func (s *Server) endpoint(rt route) gin.HandlerFunc {
	return func(g *gin.Context) {
		started := time.Now()
		r := s.newReq(g)
		rate := map[string]string{}
		rep, err := func() (rep *reply, err error) {
			defer func() {
				if v := recover(); v != nil {
					slog.Error("panic", "path", r.path, "value", v, "stack", string(debug.Stack()))
					err = problem("internal-error")
				}
			}()
			if cl := g.Request.ContentLength; cl > MaxBody {
				return nil, problem("payload-too-large")
			}
			body, rerr := io.ReadAll(io.LimitReader(g.Request.Body, MaxBody+1))
			if rerr != nil {
				return nil, problem("malformed-request")
			}
			if len(body) > MaxBody {
				return nil, problem("payload-too-large")
			}
			r.body = body
			if rt.testOnly && !s.Settings.TestMode {
				return nil, errNotFound()
			}
			if rt.ipLimit != "" {
				d, lerr := s.Redis.Hit(r.ctx(), rt.ipLimit, r.ip, ipQuota[rt.ipLimit], time.Minute)
				if lerr == nil { // Redis down: limits fail open (ADR 0003, code review C9)
					rate = d.Headers
					if !d.Allowed {
						return nil, problem("rate-limited")
					}
				} else {
					slog.Warn("rate limit unavailable", "error", lerr)
				}
			}
			if rt.auth {
				if aerr := s.authenticate(r); aerr != nil {
					return nil, aerr
				}
				d, lerr := s.Redis.Hit(r.ctx(), "user", r.userID, 120, time.Minute)
				if lerr == nil {
					rate = d.Headers
					if !d.Allowed {
						return nil, problem("rate-limited")
					}
				} else {
					slog.Warn("rate limit unavailable", "error", lerr)
				}
				if rt.userLimit != "" { // counted on every request that passed `user`, whatever its outcome
					q := userQuota[rt.userLimit]
					d, lerr := s.Redis.Hit(r.ctx(), rt.userLimit, r.userID, q.n, q.window)
					if lerr == nil {
						rate = mergeLimits(rate, d.Headers)
						if !d.Allowed {
							return nil, problem("rate-limited")
						}
					} else {
						slog.Warn("rate limit unavailable", "error", lerr)
					}
				}
			}
			return rt.h(s, r)
		}()
		if err != nil {
			var p *Problem
			if !errors.As(err, &p) {
				slog.Error("unhandled error", "path", r.path, "error", err)
				p = problem("internal-error")
			}
			rep = s.problemReply(p, r)
		}
		for k, v := range rate {
			if _, set := rep.headers[k]; !set {
				rep.headers[k] = v
			}
		}
		s.write(g, r, rep, started)
	}
}

var ipQuota = map[string]int{"login": 10, "register": 10, "refresh": 30}

// userQuota are the extra per-user policies (spec 2.0 §3.5).
var userQuota = map[string]struct {
	n      int
	window time.Duration
}{"invite": {20, 600 * time.Second}}

// mergeLimits lists two policies of one request in each RateLimit header (spec §3.5); the
// second policy's Retry-After wins.
func mergeLimits(first, second map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range first {
		out[k] = v
	}
	for _, name := range []string{"RateLimit-Policy", "RateLimit"} {
		if out[name] == "" {
			out[name] = second[name]
		} else {
			out[name] += ", " + second[name]
		}
	}
	if v, ok := second["Retry-After"]; ok {
		out["Retry-After"] = v
	}
	return out
}

func (s *Server) authenticate(r *req) error {
	h, _ := r.header("Authorization")
	token, found := strings.CutPrefix(h, "Bearer ")
	if !found {
		return problem("unauthorized")
	}
	sub := s.Issuer.Verify(strings.TrimSpace(token), s.now())
	if sub == "" {
		return problem("unauthorized")
	}
	if _, err := s.Store.R.GetUser(r.ctx(), sub); errors.Is(err, sql.ErrNoRows) {
		return problem("unauthorized")
	} else if err != nil {
		return err
	}
	r.userID = sub
	return nil
}

// Handler builds the Gin engine with every route of the contract.
func (s *Server) Handler() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	e := gin.New()
	e.RedirectTrailingSlash = false
	e.RedirectFixedPath = false
	e.HandleMethodNotAllowed = true
	e.UseRawPath = false
	e.ContextWithFallback = true
	if s.OTel != nil {
		e.Use(s.OTel)
	}
	e.Use(func(g *gin.Context) {
		// Every response, operational endpoints included, carries both (spec §3.7).
		g.Header("X-Content-Type-Options", "nosniff")
		g.Header("X-Request-Id", requestID(g.GetHeader("X-Request-Id")))
		g.Next()
	})
	s.routes = s.operations()
	for i := range s.routes {
		rt := &s.routes[i]
		rt.re = regexp.MustCompile("^" + regexp.MustCompile(`:[A-Za-z]+`).ReplaceAllString(regexp.QuoteMeta(rt.path), `[^/]+`) + "$")
		e.Handle(rt.method, rt.path, s.endpoint(*rt))
		if rt.method == http.MethodGet {
			e.Handle(http.MethodHead, rt.path, s.endpoint(*rt))
		}
	}
	for _, op := range s.operational() {
		e.GET(op.path, op.h)
		e.HEAD(op.path, op.h)
	}
	e.NoRoute(s.fallback)
	e.NoMethod(s.fallback)
	return e
}

// fallback answers 404 for an unknown path and 405 (with Allow) for a known path called with a
// method the contract does not declare (spec §3.1).
func (s *Server) fallback(g *gin.Context) {
	started := time.Now()
	r := s.newReq(g)
	allowed := map[string]bool{}
	for _, rt := range s.routes {
		if rt.re.MatchString(r.path) {
			allowed[rt.method] = true
		}
	}
	for _, op := range s.operational() {
		if op.path == r.path {
			allowed[http.MethodGet] = true
		}
	}
	p := errNotFound()
	if len(allowed) > 0 {
		methods := make([]string, 0, len(allowed))
		for m := range allowed {
			methods = append(methods, m)
		}
		sort.Strings(methods)
		p = &Problem{Code: "method-not-allowed", Headers: map[string]string{"Allow": strings.Join(methods, ", ")}}
	}
	s.write(g, r, s.problemReply(p, r), started)
}

// ---------------------------------------------------------------- generic JSON body helpers

type obj map[string]any

func (o obj) has(k string) bool { _, ok := o[k]; return ok }

func (o obj) str(k string) string { v, _ := o[k].(string); return v }

// nstr returns the value as a nullable string (absent or null → nil).
func (o obj) nstr(k string) *string {
	v, ok := o[k].(string)
	if !ok {
		return nil
	}
	return &v
}

func (o obj) int(k string, def int64) int64 {
	switch v := o[k].(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(string(v), 64); err == nil {
			return int64(f)
		}
	case float64:
		return int64(v)
	}
	return def
}

func (o obj) boolean(k string, def bool) bool {
	if v, ok := o[k].(bool); ok {
		return v
	}
	return def
}

func (o obj) strings(k string) []string {
	raw, _ := o[k].([]any)
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// canonical is the canonical JSON of the body (keys sorted, no spaces) for idempotency (RN-05).
func canonical(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(normalize(v)) // encoding/json sorts map keys
	return strings.TrimRight(buf.String(), "\n")
}

func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalize(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = normalize(x)
		}
		return out
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	default:
		return v
	}
}
