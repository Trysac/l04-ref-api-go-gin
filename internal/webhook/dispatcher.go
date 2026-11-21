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
}

// New builds a dispatcher with an HTTP/1.1 client that never follows redirects and, outside
// test mode, refuses to dial a non-global address (DNS rebinding guard).
func New(out *Dispatcher) *Dispatcher {
	if out.Resolve == nil {
		out.Resolve = security.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{
		Proxy:               nil,
		ForceAttemptHTTP2:   false,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{},
		MaxIdleConnsPerHost: maxParallel,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err != nil || out.TestMode {
				return conn, err
			}
			if ap, perr := netip.ParseAddrPort(conn.RemoteAddr().String()); perr != nil || !security.GlobalIP(ap.Addr()) {
				_ = conn.Close()
				return nil, errors.New("webhook target resolved to a non-global address")
			}
			return conn, nil
		},
	}
	out.client = &http.Client{
		Timeout:       timeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	out.wake = make(chan struct{}, 1)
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

// Run loops until ctx ends.
func (d *Dispatcher) Run(ctx context.Context) {
	d.alive.Store(true)
	defer d.alive.Store(false)
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.wake:
		}
		if _, err := d.RunOnce(ctx); err != nil && ctx.Err() == nil {
			slog.Error("outbox dispatch failed", "error", err)
		}
	}
}

type job struct {
	delivery db.WebhookDelivery
	url      string
	secret   string
}

// RunOnce sends every due head delivery (at most maxParallel) and returns how many it sent.
func (d *Dispatcher) RunOnce(ctx context.Context) (int, error) {
	now := time.Now().UnixMilli()
	due, err := d.Store.R.DueDeliveries(ctx, db.DueDeliveriesParams{NowMs: now, MaxJobs: maxParallel})
	if err != nil {
		return 0, err
	}
	var jobs []job
	for _, dl := range due {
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
				return err
			}
			j = &job{delivery: dl, url: w.Url, secret: secret}
			return nil
		})
		if errors.Is(err, sql.ErrNoRows) {
			continue // leased by another replica, or the webhook was deleted
		}
		if err != nil {
			return 0, err
		}
		jobs = append(jobs, *j)
	}
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func(j job) {
			defer wg.Done()
			status := d.send(ctx, j)
			if err := d.record(ctx, j.delivery.ID, status); err != nil && ctx.Err() == nil {
				slog.Error("webhook record failed", "delivery", j.delivery.ID, "error", err)
			}
		}(j)
	}
	wg.Wait()
	return len(jobs), nil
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
