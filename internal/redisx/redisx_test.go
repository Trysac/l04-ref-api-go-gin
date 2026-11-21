package redisx

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFixedWindowAndInFlight(t *testing.T) {
	r, err := Open("")
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	ctx := context.Background()
	require.True(t, r.Embedded)
	require.NoError(t, r.Ping(ctx))
	for i := 1; i <= 3; i++ {
		d, err := r.Hit(ctx, "login", "1.2.3.4", 3, time.Minute)
		require.NoError(t, err)
		require.True(t, d.Allowed)
		require.Equal(t, 3-i, d.Remaining)
		require.Equal(t, `"login";q=3;w=60`, d.Headers["RateLimit-Policy"])
	}
	d, err := r.Hit(ctx, "login", "1.2.3.4", 3, time.Minute)
	require.NoError(t, err)
	require.False(t, d.Allowed)
	require.Contains(t, d.Headers["RateLimit"], `"login";r=0;t=`)
	require.NotEmpty(t, d.Headers["Retry-After"])
	other, _ := r.Hit(ctx, "login", "5.6.7.8", 3, time.Minute)
	require.True(t, other.Allowed, "windows are per subject")

	ok, err := r.ClaimInFlight(ctx, "u", "k", time.Second)
	require.NoError(t, err)
	require.True(t, ok)
	again, _ := r.ClaimInFlight(ctx, "u", "k", time.Second)
	require.False(t, again)
	r.ReleaseInFlight(ctx, "u", "k")
	again, _ = r.ClaimInFlight(ctx, "u", "k", time.Second)
	require.True(t, again)

	require.NoError(t, r.Clear(ctx))
	d, _ = r.Hit(ctx, "login", "1.2.3.4", 3, time.Minute)
	require.True(t, d.Allowed, "reset clears the counters")
	again, _ = r.ClaimInFlight(ctx, "u", "k", time.Second)
	require.True(t, again, "reset clears the in-flight markers")
}

func TestWindowExpiresInRealTime(t *testing.T) {
	r, err := Open("")
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	ctx := context.Background()
	_, _ = r.Hit(ctx, "p", "s", 1, 300*time.Millisecond)
	d, _ := r.Hit(ctx, "p", "s", 1, 300*time.Millisecond)
	require.False(t, d.Allowed)
	require.Eventually(t, func() bool {
		d, _ := r.Hit(ctx, "p", "s", 1, 300*time.Millisecond)
		return d.Allowed
	}, 3*time.Second, 100*time.Millisecond, "miniredis time follows the wall clock")
}

func TestBadURL(t *testing.T) {
	_, err := Open("not a url")
	require.Error(t, err)
	r, err := Open("redis://127.0.0.1:1/0", "secret")
	require.NoError(t, err)
	require.Error(t, r.Ping(context.Background()))
	require.NoError(t, r.Close())
}
