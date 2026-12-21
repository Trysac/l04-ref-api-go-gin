package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/redisx"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
)

var seedClock = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

type env struct {
	t     *testing.T
	s     *Server
	http  *httptest.Server
	fx    *contract.Seed
	wakes int
}

type resp struct {
	status int
	h      http.Header
	raw    []byte
	body   map[string]any
}

func (r resp) str(path ...string) string {
	var cur any = r.body
	for _, p := range path {
		m, _ := cur.(map[string]any)
		cur = m[p]
	}
	s, _ := cur.(string)
	return s
}

func (r resp) num(key string) float64 { f, _ := r.body[key].(float64); return f }

func (r resp) data() []map[string]any {
	raw, _ := r.body["data"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		m, _ := v.(map[string]any)
		out = append(out, m)
	}
	return out
}

func newEnv(t *testing.T, testMode bool) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenForTest(ctx, filepath.Join(t.TempDir(), "aforo.db"))
	require.NoError(t, err)
	rds, err := redisx.Open("")
	require.NoError(t, err)
	iss, err := security.NewIssuer("")
	require.NoError(t, err)
	box, err := security.NewSecretBox("test-key")
	require.NoError(t, err)
	settings := config.Settings{TestMode: testMode, TrustedProxies: map[string]bool{"127.0.0.1": true}}
	var clock config.Clock = config.SystemClock{}
	if testMode {
		clock = config.FixedClock{T: seedClock}
	}
	e := &env{t: t}
	srv, err := New(ctx, Deps{Settings: settings, Store: st, Redis: rds, Clock: clock, Issuer: iss, Box: box,
		Wake: func() { e.wakes++ }})
	require.NoError(t, err)
	e.s = srv
	e.http = httptest.NewServer(srv.Handler())
	e.fx = srv.seed
	t.Cleanup(func() {
		e.http.Close()
		_ = rds.Close()
		_ = st.Close()
	})
	return e
}

func (e *env) org(slug string) string   { return e.fx.Fixtures.Orgs[slug] }
func (e *env) user(name string) string  { return e.fx.Fixtures.Users[name].ID }
func (e *env) event(name string) string { return e.fx.Fixtures.Events[name] }
func (e *env) venue(name string) string { return e.fx.Fixtures.Venues[name] }

// token issues an access token directly (the login path is tested separately).
func (e *env) token(name string) string {
	tok, err := e.s.Issuer.Issue(e.user(name), seedClock)
	require.NoError(e.t, err)
	return tok
}

// do sends a request; body may be nil, a string (sent as is) or any JSON value.
// headers are name, value pairs; "auth" sets the bearer token.
func (e *env) do(method, path string, body any, headers ...string) resp {
	e.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		require.NoError(e.t, err)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.http.URL+path, reader)
	require.NoError(e.t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "auth" {
			req.Header.Set("Authorization", "Bearer "+headers[i+1])
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := client.Do(req)
	require.NoError(e.t, err)
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(e.t, err)
	out := resp{status: res.StatusCode, h: res.Header, raw: raw}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

// expect asserts a status and, for problems, the code.
func (e *env) expect(r resp, status int, code ...string) resp {
	e.t.Helper()
	require.Equal(e.t, status, r.status, string(r.raw))
	if len(code) > 0 {
		require.Equal(e.t, code[0], r.str("code"), string(r.raw))
		require.Equal(e.t, "application/problem+json", r.h.Get("Content-Type"))
		require.NotEmpty(e.t, r.str("traceId"))
	}
	return r
}

func newKey() string { return newID() }

// client caps connections: 500 goroutines share 64 sockets (the Windows accept backlog of a
// test server is small); every request still runs concurrently with the others.
var client = &http.Client{Transport: &http.Transport{MaxConnsPerHost: 64, MaxIdleConnsPerHost: 64}}
