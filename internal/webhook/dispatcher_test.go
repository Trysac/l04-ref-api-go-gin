package webhook

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/Trysac/l04-ref-api-go-gin/internal/contract"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

type receiver struct {
	mu     sync.Mutex
	status int
	got    []*http.Request
	bodies [][]byte
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, req)
	r.bodies = append(r.bodies, body)
	w.WriteHeader(r.status)
}

type fixture struct {
	st   *store.Store
	d    *Dispatcher
	rcv  *receiver
	hook string
	box  *security.SecretBox
}

var clock = config.FixedClock{T: time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)}

func setup(t *testing.T, status int) *fixture {
	t.Helper()
	ctx := context.Background()
	st, err := store.OpenFresh(ctx, filepath.Join(t.TempDir(), "w.db"))
	require.NoError(t, err)
	box, _ := security.NewSecretBox("k")
	seed, err := contract.LoadSeed()
	require.NoError(t, err)
	require.NoError(t, st.Reset(ctx, seed, "$argon2id$v=19$m=1,t=1,p=1$AA$AA", box.Seal))
	rcv := &receiver{status: status}
	srv := httptest.NewServer(rcv)
	t.Cleanup(func() { srv.Close(); _ = st.Close() })
	sealed, _ := box.Seal("whsec_test")
	hook := "01a1fd7b-0000-7000-8000-000000000001"
	require.NoError(t, st.Write(ctx, func(q store.Queries) error {
		return q.CreateWebhook(ctx, db.CreateWebhookParams{ID: hook, OrgID: seed.Fixtures.Orgs["northwind"],
			Url: srv.URL + "/hooks/x", Events: `["event.updated"]`, SealedSecret: sealed, Active: 1, Version: 1,
			CreatedAt: "2027-03-01T12:00:00.000000Z"})
	}))
	attempts := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "t"}, []string{"outcome"})
	d := New(&Dispatcher{Store: st, Box: box, Clock: clock, TestMode: true, Attempts: attempts})
	return &fixture{st: st, d: d, rcv: rcv, hook: hook, box: box}
}

func (f *fixture) deliver(t *testing.T, id, resource string) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, f.st.Write(ctx, func(q store.Queries) error {
		return q.CreateDelivery(ctx, db.CreateDeliveryParams{ID: id, WebhookID: f.hook, OrgID: "o", EventType: "event.updated",
			PayloadID: "p-" + id, ResourceID: resource, Body: []byte(`{"id":"p-` + id + `"}`), TraceID: strings.Repeat("a", 32),
			NextAttemptAt: sql.NullString{String: "2027-03-01T12:00:00.000000Z", Valid: true},
			DueUnixMs:     time.Now().UnixMilli(), CreatedAt: "2027-03-01T12:00:00.000000Z"})
	}))
}

func (f *fixture) get(t *testing.T, id string) db.WebhookDelivery {
	d, err := f.st.R.GetDelivery(context.Background(), id)
	require.NoError(t, err)
	return d
}

func TestSuccessIsSignedAndRecorded(t *testing.T) {
	f := setup(t, 204)
	f.deliver(t, "d1", "r1")
	n, err := f.d.RunOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Len(t, f.rcv.got, 1)
	req := f.rcv.got[0]
	require.Equal(t, "event.updated", req.Header.Get("Aforo-Event-Type"))
	require.Equal(t, "d1", req.Header.Get("Aforo-Delivery-Id"))
	sig := req.Header.Get("Aforo-Signature")
	ts := strings.TrimPrefix(strings.Split(sig, ",")[0], "t=")
	var unix int64
	require.NoError(t, json.Unmarshal([]byte(ts), &unix))
	require.Equal(t, security.WebhookSignature("whsec_test", unix, f.rcv.bodies[0]), sig)
	require.Contains(t, req.Header.Get("traceparent"), strings.Repeat("a", 32))
	d := f.get(t, "d1")
	require.Equal(t, "succeeded", d.Status)
	require.Equal(t, int64(1), d.Attempts)
	require.False(t, d.NextAttemptAt.Valid)
	n, _ = f.d.RunOnce(context.Background())
	require.Zero(t, n, "nothing left to send")
}

func TestFailureSchedulesRetryAndRedeliverReattempts(t *testing.T) {
	f := setup(t, 500)
	f.deliver(t, "d1", "r1")
	_, err := f.d.RunOnce(context.Background())
	require.NoError(t, err)
	d := f.get(t, "d1")
	require.Equal(t, "pending", d.Status)
	require.Equal(t, int64(500), d.ResponseStatus.Int64)
	require.Equal(t, "2027-03-01T12:01:00.000000Z", d.NextAttemptAt.String, "1 minute back-off")
	require.Equal(t, "2027-03-01T12:00:00.000000Z", d.LastAttemptAt.String, "business clock (spec 1.1, #17)")
	require.Greater(t, d.DueUnixMs, time.Now().Add(50*time.Second).UnixMilli())
	n, _ := f.d.RunOnce(context.Background())
	require.Zero(t, n, "not due yet")
	// Redeliver makes it due now (what the API does).
	ctx := context.Background()
	require.NoError(t, f.st.Write(ctx, func(q store.Queries) error {
		return q.Redeliver(ctx, db.RedeliverParams{DueUnixMs: time.Now().UnixMilli(), ID: "d1",
			NextAttemptAt: sql.NullString{String: "x", Valid: true}})
	}))
	n, _ = f.d.RunOnce(context.Background())
	require.Equal(t, 1, n)
	require.Equal(t, int64(2), f.get(t, "d1").Attempts)
}

func TestSevenAttemptsThenFailed(t *testing.T) {
	f := setup(t, 500)
	f.deliver(t, "d1", "r1")
	ctx := context.Background()
	for i := 0; i < maxAttempts; i++ {
		require.NoError(t, f.st.Write(ctx, func(q store.Queries) error {
			return q.Redeliver(ctx, db.RedeliverParams{DueUnixMs: time.Now().UnixMilli(), ID: "d1",
				NextAttemptAt: sql.NullString{String: "x", Valid: true}})
		}))
		_, err := f.d.RunOnce(ctx)
		require.NoError(t, err)
	}
	d := f.get(t, "d1")
	require.Equal(t, "failed", d.Status)
	require.Equal(t, int64(maxAttempts), d.Attempts)
}

func TestPerResourceOrder(t *testing.T) {
	f := setup(t, 500)
	f.deliver(t, "a1", "res-a")
	f.deliver(t, "a2", "res-a")
	f.deliver(t, "b1", "res-b")
	n, err := f.d.RunOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, n, "one head per resource")
	ids := []string{f.rcv.got[0].Header.Get("Aforo-Delivery-Id"), f.rcv.got[1].Header.Get("Aforo-Delivery-Id")}
	require.ElementsMatch(t, []string{"a1", "b1"}, ids)
	require.Zero(t, f.get(t, "a2").Attempts, "a2 waits behind the failing a1 (issue #14)")
}

func TestRedeliverRequestedDuringAttempt(t *testing.T) {
	f := setup(t, 500)
	f.deliver(t, "d1", "r1")
	ctx := context.Background()
	require.NoError(t, f.st.Write(ctx, func(q store.Queries) error { return q.RequestRedeliver(ctx, "d1") }))
	_, err := f.d.RunOnce(ctx)
	require.NoError(t, err)
	d := f.get(t, "d1")
	require.Equal(t, "pending", d.Status)
	require.LessOrEqual(t, d.DueUnixMs, time.Now().UnixMilli(), "one more immediate attempt")
}

func TestOutsideTestModeRefusesLoopback(t *testing.T) {
	f := setup(t, 204)
	f.d.TestMode = false
	f.deliver(t, "d1", "r1")
	_, err := f.d.RunOnce(context.Background())
	require.NoError(t, err)
	require.Empty(t, f.rcv.got, "the SSRF guard runs on every attempt")
	require.Equal(t, "pending", f.get(t, "d1").Status)
}

func TestRunLoopAndWake(t *testing.T) {
	f := setup(t, 204)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.d.Run(ctx); close(done) }()
	require.Eventually(t, f.d.Alive, time.Second, 10*time.Millisecond)
	f.deliver(t, "d1", "r1")
	f.d.Wake()
	f.d.Wake() // a second wake never blocks
	require.Eventually(t, func() bool { return f.get(t, "d1").Status == "succeeded" }, 5*time.Second, 50*time.Millisecond)
	cancel()
	<-done
	require.False(t, f.d.Alive())
}

// A secret that cannot be opened is a failed attempt that backs off, never a stalled queue (C2).
func TestUndecryptableSecretIsAFailedAttempt(t *testing.T) {
	f := setup(t, 204)
	ctx := context.Background()
	other, _ := security.NewSecretBox("another key")
	sealed, _ := other.Seal("whsec_x")
	require.NoError(t, f.st.Write(ctx, func(q store.Queries) error {
		return q.(*db.Queries).Exec(ctx, "UPDATE webhook_subscriptions SET sealed_secret = x'"+fmt.Sprintf("%x", sealed)+"'")
	}))
	f.deliver(t, "d1", "r1")
	f.deliver(t, "d2", "r2")
	n, err := f.d.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.Empty(t, f.rcv.got, "nothing is sent without a secret")
	d := f.get(t, "d1")
	require.Equal(t, "pending", d.Status)
	require.Equal(t, int64(1), d.Attempts)
}

func TestFairAcrossOrganizations(t *testing.T) {
	due := []db.WebhookDelivery{{ID: "a1", OrgID: "a"}, {ID: "a2", OrgID: "a"}, {ID: "a3", OrgID: "a"}, {ID: "b1", OrgID: "b"}, {ID: "c1", OrgID: "c"}}
	var ids []string
	for _, d := range fair(due, 4) {
		ids = append(ids, d.ID)
	}
	require.Equal(t, []string{"a1", "b1", "c1", "a2"}, ids)
	require.Empty(t, fair(nil, 4))
}

// Outside test mode the dialer refuses a non-global address even after the URL check passed, so
// a name that resolves to a public address at check time and to loopback or a private range at
// connect time (DNS rebinding) is never reached (security review S7). Test mode dials anything.
func TestDialerRefusesNonGlobalAddresses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	dial := func(testMode bool, addr string) error {
		d := New(&Dispatcher{TestMode: testMode})
		c, err := d.client.Transport.(*http.Transport).DialContext(context.Background(), "tcp", addr)
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	for _, addr := range []string{ln.Addr().String(), "10.0.0.1:443", "192.168.1.1:443", "[::1]:443", "169.254.169.254:80"} {
		err := dial(false, addr)
		require.Error(t, err, addr)
		require.Contains(t, err.Error(), "non-global", addr)
	}
	require.NoError(t, dial(true, ln.Addr().String()))
}
