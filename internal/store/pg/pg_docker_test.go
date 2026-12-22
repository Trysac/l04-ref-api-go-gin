//go:build docker

// Integration tests on a real PostgreSQL 18 (docker-phase task D1): `go test -tags docker ./internal/store/pg/`.
package pg

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// PostgresImage is the official image pinned by tag and digest (docs/docker-phase.md).
const PostgresImage = "postgres:18.7-trixie@sha256:768da55bc59463b98ff61568830df30af8bd092a37cd58b96de65ce3ceb8b2a1"

func start(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	c, err := tcpg.Run(ctx, PostgresImage, tcpg.WithDatabase("aforo"), tcpg.WithUsername("aforo"),
		tcpg.WithPassword("aforo"), testcontainers.WithWaitStrategy(wait.ForListeningPort("5432/tcp")),
		// every container gets a memory limit (docker phase rule); compose gives PostgreSQL 512 MiB
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) { hc.Memory = 512 << 20 }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Terminate(ctx) })
	url, err := c.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	st, err := Open(ctx, url)
	require.NoError(t, err)
	t.Cleanup(st.Close)
	return st
}

// The conditional UPDATE under 300 concurrent transactions on PostgreSQL (ADR 0001).
func TestConditionalUpdateRaceOnPostgres(t *testing.T) {
	st := start(t)
	ctx := context.Background()
	org, venue, event := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	require.NoError(t, st.Write(ctx, func(q *Queries) error {
		if _, err := st.Pool.Exec(ctx, `INSERT INTO organizations (id,name,slug,locale,created_at) VALUES ($1,'o','o','en',$2)`, org, now); err != nil {
			return err
		}
		if _, err := st.Pool.Exec(ctx, `INSERT INTO venues (id,org_id,name,timezone,version,created_at,updated_at) VALUES ($1,$2,'v','UTC',1,$3,$3)`, venue, org, now); err != nil {
			return err
		}
		_, err := st.Pool.Exec(ctx, `INSERT INTO events (id,org_id,venue_id,title,start_at,end_at,capacity,waitlist_enabled,cancellation_window_minutes,status,version,created_at,updated_at)
			VALUES ($1,$2,$3,'race',$4,$5,50,true,120,'published',1,$6,$6)`, event, org, venue, now.Add(time.Hour), now.Add(2*time.Hour), now)
		return err
	}))
	var mu sync.Mutex
	outcome := map[string]int{}
	var wg sync.WaitGroup
	for range 300 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := "full"
			err := st.Write(ctx, func(q *Queries) error {
				if _, err := q.ReserveSeats(ctx, ReserveSeatsParams{Seats: 1, ID: event}); err == nil {
					result = "confirmed"
					return nil
				} else if !IsNoRows(err) {
					return err
				}
				if _, err := q.ReserveWaitlist(ctx, ReserveWaitlistParams{Seats: 1, ID: event}); err == nil {
					result = "waitlisted"
					return nil
				} else if !IsNoRows(err) {
					return err
				}
				return nil
			})
			require.NoError(t, err)
			mu.Lock()
			outcome[result]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	require.Equal(t, map[string]int{"confirmed": 50, "waitlisted": 25, "full": 225}, outcome)
}

// Two dispatchers claiming at the same time never get the same delivery (SKIP LOCKED).
func TestSkipLockedClaim(t *testing.T) {
	st := start(t)
	ctx := context.Background()
	hook := uuid.NewString()
	now := time.Now()
	for i := range 20 {
		_, err := st.Pool.Exec(ctx, `INSERT INTO webhook_deliveries (id,webhook_id,org_id,event_type,payload_id,resource_id,body,trace_id,status,due_unix_ms,created_at)
			VALUES ($1,$2,$3,'event.updated',$4,$5,'{}','t','pending',$6,$7)`,
			uuid.NewString(), hook, uuid.NewString(), uuid.NewString(), uuid.NewString(), now.UnixMilli()-int64(i), now)
		require.NoError(t, err)
	}
	var mu sync.Mutex
	seen := map[string]int{}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := st.Q.ClaimDueDeliveries(ctx, ClaimDueDeliveriesParams{
				LeaseUntil: now.Add(time.Minute).UnixMilli(), NowMs: now.UnixMilli() + 1, MaxJobs: 20})
			require.NoError(t, err)
			mu.Lock()
			for _, r := range rows {
				seen[r.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	for id, n := range seen {
		require.Equal(t, 1, n, id)
	}
	require.Len(t, seen, 20)
}
