// Package webhook is the outbox dispatcher (spec §3.6): a goroutine polls the outbox every
// 250 ms, leases the head delivery of each (subscription, resource) queue, sends at most four
// attempts at a time and retries after 1, 2, 4, 8, 16 and 32 minutes of real time.
package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Trysac/l04-ref-api-go-gin/internal/config"
	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// Retry schedule: 7 automatic attempts in total.
var retryMinutes = []int{1, 2, 4, 8, 16, 32}

const (
	maxAttempts = 7
	poll        = 250 * time.Millisecond
	timeout     = 10 * time.Second
	maxParallel = 4 // the suite's receiver on Windows drops connections above this (L01 E008)
	lease       = 30 * time.Second
)

// Dispatcher delivers the outbox.
type Dispatcher struct {
	Store    *store.Store
	Box      *security.SecretBox
	Clock    config.Clock
	TestMode bool
	Resolve  security.Resolver
	Attempts *prometheus.CounterVec
	client   *http.Client
	wake     chan struct{}
	alive    atomic.Bool
	slots    chan struct{} // at most maxParallel attempts in flight
	inFlight sync.WaitGroup
}

// New builds a dispatcher with an HTTP/1.1 client that never follows redirects and, outside
// test mode, refuses to dial a non-global address (DNS rebinding guard).
func New(out *Dispatcher) *Dispatcher {
	if out.Resolve == nil {
		out.Resolve = security.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	if !out.TestMode {
		// Checked before the TCP connect (DNS rebinding guard; security review S7).
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !security.GlobalIP(ap.Addr()) {
				return errors.New("webhook target resolved to a non-global address")
			}
			return nil
		}
	}
	transport := &http.Transport{
		Proxy:               nil,
		ForceAttemptHTTP2:   false,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		MaxIdleConnsPerHost: maxParallel,
		DialContext:         dialer.DialContext,
	}
	out.client = &http.Client{
		Timeout:       timeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	out.wake = make(chan struct{}, 1)
	out.slots = make(chan struct{}, maxParallel)
	return out
}

// Wake nudges the loop after a commit that created deliveries.
func (d *Dispatcher) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Alive reports whether the loop runs (readiness).
func (d *Dispatcher) Alive() bool { return d.alive.Load() }

// Run loops until ctx ends, then waits for the attempts in flight.
func (d *Dispatcher) Run(ctx context.Context) {
	d.alive.Store(true)
	defer d.alive.Store(false)
	defer d.inFlight.Wait()
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.wake:
		}
		if _, err := d.dispatch(ctx); err != nil && ctx.Err() == nil {
			slog.Error("outbox dispatch failed", "error", err)
		}
	}
}

type job struct {
	delivery db.WebhookDelivery
	url      string
	secret   string
}

// RunOnce starts every due attempt that fits in the free slots and waits for them (tests).
func (d *Dispatcher) RunOnce(ctx context.Context) (int, error) {
	n, err := d.dispatch(ctx)
	d.inFlight.Wait()
	return n, err
}

// fair picks due heads round-robin across organizations, so one tenant's slow or dead endpoints
// cannot take every slot (security review S3).
func fair(due []db.WebhookDelivery, n int) []db.WebhookDelivery {
	byOrg := map[string][]db.WebhookDelivery{}
	var orgs []string
	for _, d := range due {
		if _, seen := byOrg[d.OrgID]; !seen {
			orgs = append(orgs, d.OrgID)
		}
		byOrg[d.OrgID] = append(byOrg[d.OrgID], d)
	}
	var out []db.WebhookDelivery
	for len(out) < n {
		progressed := false
		for _, o := range orgs {
			if len(out) < n && len(byOrg[o]) > 0 {
				out = append(out, byOrg[o][0])
				byOrg[o] = byOrg[o][1:]
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

// dispatch leases due heads into free slots and starts their attempts without waiting: a slow
// receiver only holds its own slot (code review C3). A delivery that cannot be leased is skipped,
// never the whole round (C2).
func (d *Dispatcher) dispatch(ctx context.Context) (int, error) {
	free := maxParallel - len(d.slots)
	if free <= 0 {
		return 0, nil
	}
	due, err := d.Store.R.DueDeliveries(ctx, db.DueDeliveriesParams{NowMs: time.Now().UnixMilli(), MaxJobs: 50})
	if err != nil {
		return 0, err
	}
	started := 0
	for _, dl := range fair(due, free) {
		j, err := d.lease(ctx, dl)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				slog.Error("webhook lease failed", "delivery", dl.ID, "error", err)
			}
			continue
		}
		d.slots <- struct{}{}
		d.inFlight.Add(1)
		started++
		go func(j job) {
			defer d.inFlight.Done()
			defer func() { <-d.slots }()
			status := 0
			if j.secret != "" {
				status = d.send(ctx, j)
			}
			if err := d.record(context.WithoutCancel(ctx), j.delivery.ID, status); err != nil {
				slog.Error("webhook record failed", "delivery", j.delivery.ID, "error", err)
			}
		}(*j)
	}
	return started, nil
}

// lease takes the delivery for this process. A secret that cannot be opened is a failed attempt
// (empty secret), so the delivery backs off instead of blocking the queue.
func (d *Dispatcher) lease(ctx context.Context, dl db.WebhookDelivery) (*job, error) {
	var j *job
	err := d.Store.Write(ctx, func(q *db.Queries) error {
		if _, err := q.LeaseDelivery(ctx, db.LeaseDeliveryParams{
			LeaseUntil: time.Now().Add(lease).UnixMilli(), ID: dl.ID, NowMs: time.Now().UnixMilli(),
		}); err != nil {
			return err
		}
		w, err := q.GetWebhook(ctx, dl.WebhookID)
		if err != nil {
			return err
		}
		secret, err := d.Box.Open(w.SealedSecret)
		if err != nil {
			slog.Error("webhook secret cannot be opened (AFORO_WEBHOOK_SECRET_KEY changed?)", "webhook", w.ID)
			secret = ""
		}
		j = &job{delivery: dl, url: w.Url, secret: secret}
		return nil
	})
	return j, err
}

// send performs one attempt; 0 means a transport error (or the SSRF guard refused the URL).
func (d *Dispatcher) send(ctx context.Context, j job) int {
	if !d.TestMode && !security.PublicHTTPS(ctx, j.url, d.Resolve) {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.url, bytes.NewReader(j.delivery.Body))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Aforo-Event-Type", j.delivery.EventType)
	req.Header.Set("Aforo-Delivery-Id", j.delivery.ID)
	req.Header.Set("Aforo-Signature", security.WebhookSignature(j.secret, time.Now().Unix(), j.delivery.Body))
	req.Header.Set("traceparent", "00-"+j.delivery.TraceID+"-"+security.RandomHex(8)+"-01")
	resp, err := d.client.Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// record stores the attempt: 2xx succeeded; otherwise retry with back-off or fail after 7.
// lastAttemptAt / nextAttemptAt use the business clock like the oracle (issue #17); the due
// time itself is real time.
func (d *Dispatcher) record(ctx context.Context, id string, status int) error {
	return d.Store.Write(ctx, func(q *db.Queries) error {
		dl, err := q.GetDelivery(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // dropped meanwhile (webhook deleted or state reset)
		}
		if err != nil {
			return err
		}
		now := d.Clock.Now()
		attempts := dl.Attempts + 1
		p := db.RecordAttemptParams{
			ID:            id,
			LastAttemptAt: sql.NullString{String: domain.FormatStore(now), Valid: true},
			DueUnixMs:     dl.DueUnixMs,
		}
		if status != 0 {
			p.ResponseStatus = sql.NullInt64{Int64: int64(status), Valid: true}
		}
		outcome := "pending"
		switch {
		case status >= 200 && status < 300:
			p.Status, outcome = "succeeded", "succeeded"
		case attempts >= maxAttempts:
			p.Status, outcome = "failed", "failed"
		default:
			delay := time.Duration(retryMinutes[attempts-1]) * time.Minute
			p.Status = "pending"
			p.DueUnixMs = time.Now().Add(delay).UnixMilli()
			p.NextAttemptAt = sql.NullString{String: domain.FormatStore(now.Add(delay)), Valid: true}
		}
		if err := q.RecordAttempt(ctx, p); err != nil {
			return err
		}
		if d.Attempts != nil {
			d.Attempts.WithLabelValues(outcome).Inc()
		}
		if dl.RedeliverRequested == 1 { // a redeliver arrived during this attempt
			return q.Redeliver(ctx, db.RedeliverParams{
				NextAttemptAt: sql.NullString{String: domain.FormatStore(now), Valid: true},
				DueUnixMs:     time.Now().UnixMilli(), ID: id,
			})
		}
		return nil
	})
}
