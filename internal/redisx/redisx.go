// Package redisx is L04's use of Redis (sheet §3, ADR 0003 "Redis only for what can be lost"):
// fixed-window rate limits shared by every replica and the "in progress" marker of idempotency
// keys. Without AFORO_REDIS_URL (local-lite) it starts an in-process miniredis, so the same
// go-redis code and Lua script run without Docker.
package redisx

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// Redis wraps the client and, in local-lite, the embedded server.
type Redis struct {
	C    *redis.Client
	mini *miniredis.Miniredis
	stop chan struct{}
	once sync.Once
	// Embedded reports whether this is the in-process miniredis.
	Embedded bool
}

// Open connects to url (password overrides the one in the URL), or starts an embedded
// miniredis when url is empty.
func Open(url string, password ...string) (*Redis, error) {
	if url != "" {
		opts, err := redis.ParseURL(url)
		if err != nil {
			return nil, fmt.Errorf("AFORO_REDIS_URL: %w", err)
		}
		if len(password) > 0 && password[0] != "" {
			opts.Password = password[0]
		}
		return &Redis{C: redis.NewClient(opts)}, nil
	}
	m, err := miniredis.Run()
	if err != nil {
		return nil, err
	}
	r := &Redis{C: redis.NewClient(&redis.Options{Addr: m.Addr()}), mini: m, stop: make(chan struct{}), Embedded: true}
	// miniredis keeps its own clock: advance it with real time so TTLs expire as in Redis.
	go func() {
		last := time.Now()
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case now := <-t.C:
				m.FastForward(now.Sub(last))
				last = now
			}
		}
	}()
	return r, nil
}

// Close stops the client (and the embedded server).
func (r *Redis) Close() error {
	err := r.C.Close()
	if r.mini != nil {
		r.once.Do(func() { close(r.stop) })
		r.mini.Close()
	}
	return err
}

// Ping checks the connection (readiness).
func (r *Redis) Ping(ctx context.Context) error { return r.C.Ping(ctx).Err() }

// fixedWindow counts one hit; the window starts at the first hit and lasts ARGV[1] ms.
// One EVALSHA per request (go-redis falls back to EVAL when the script is not cached).
var fixedWindow = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
local ttl = redis.call('PTTL', KEYS[1])
return {n, ttl}
`)

// Decision is the outcome of one rate-limited request.
type Decision struct {
	Allowed      bool
	Remaining    int
	ResetSeconds int
	Headers      map[string]string
}

// Hit counts a request of policy for subject against quota per window (spec §3.5).
func (r *Redis) Hit(ctx context.Context, policy, subject string, quota int, window time.Duration) (Decision, error) {
	res, err := fixedWindow.Run(ctx, r.C, []string{"rl:" + policy + ":" + subject}, window.Milliseconds()).Int64Slice()
	if err != nil {
		return Decision{}, err
	}
	n, ttl := int(res[0]), res[1]
	if ttl < 0 {
		ttl = window.Milliseconds()
	}
	reset := int(math.Max(1, math.Ceil(float64(ttl)/1000)))
	remaining := max(0, quota-n)
	d := Decision{Allowed: n <= quota, Remaining: remaining, ResetSeconds: reset, Headers: map[string]string{
		"RateLimit-Policy": fmt.Sprintf(`"%s";q=%d;w=%d`, policy, quota, int(window.Seconds())),
		"RateLimit":        fmt.Sprintf(`"%s";r=%d;t=%d`, policy, remaining, reset),
	}}
	if !d.Allowed {
		d.Headers["Retry-After"] = fmt.Sprint(reset)
	}
	return d, nil
}

// ClaimInFlight marks (user, key) as being processed: SET NX PX (sheet §3). False means another
// request with the same key is in progress (409 idempotency-in-progress).
func (r *Redis) ClaimInFlight(ctx context.Context, user, key string, ttl time.Duration) (bool, error) {
	return r.C.SetNX(ctx, "idem:"+user+":"+key, "1", ttl).Result()
}

// ReleaseInFlight clears the marker once the outcome is recorded (or the request failed).
func (r *Redis) ReleaseInFlight(ctx context.Context, user, key string) {
	r.C.Del(ctx, "idem:"+user+":"+key)
}

// Clear drops every counter and marker (POST /__test__/reset).
func (r *Redis) Clear(ctx context.Context) error {
	for _, pattern := range []string{"rl:*", "idem:*"} {
		iter := r.C.Scan(ctx, 0, pattern, 500).Iterator()
		for iter.Next(ctx) {
			if err := r.C.Del(ctx, iter.Val()).Err(); err != nil {
				return err
			}
		}
		if err := iter.Err(); err != nil {
			return err
		}
	}
	return nil
}
