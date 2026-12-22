package api

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// A redeliver that arrives while an attempt holds the lease is not lost: it is recorded on the
// delivery and the dispatcher schedules one more attempt right after the running one (spec §3.6).
// Deleting a subscription needs the owner and its current ETag, and takes its deliveries with it.
func TestRedeliverDuringAnAttemptAndDelete(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	ava, noah := e.token("ava"), e.token("noah") // owner and staff of northwind
	created := e.expect(e.do("POST", e.nw("/webhooks"), map[string]any{"url": "http://127.0.0.1:9/hook",
		"events": []string{"event.updated"}}, "auth", ava), 201)
	hook := e.nw("/webhooks/" + created.str("id"))
	etag := e.expect(e.do("GET", hook, nil, "auth", ava), 200).h.Get("ETag")
	ev := e.expect(e.do("GET", e.nw("/events/"+e.event("northwindOpen")), nil, "auth", ava), 200)
	e.expect(e.do("PATCH", e.nw("/events/"+e.event("northwindOpen")), map[string]any{"title": "Leased"},
		"auth", ava, "If-Match", ev.h.Get("ETag")), 200)
	ds := e.expect(e.do("GET", hook+"/deliveries", nil, "auth", ava), 200).data()
	require.Len(t, ds, 1)
	id := ds[0]["id"].(string)

	// the dispatcher has leased it and is sending
	require.NoError(t, e.s.Store.Write(ctx, func(q store.Queries) error {
		_, err := q.LeaseDelivery(ctx, db.LeaseDeliveryParams{
			LeaseUntil: time.Now().Add(time.Minute).UnixMilli(), ID: id, NowMs: time.Now().UnixMilli()})
		return err
	}))
	e.expect(e.do("POST", hook+"/deliveries/"+id+"/redeliver", nil, "auth", noah), 403, "forbidden")
	before := e.wakes
	r := e.expect(e.do("POST", hook+"/deliveries/"+id+"/redeliver", nil, "auth", ava), 202)
	require.Equal(t, id, r.str("id"))
	require.Greater(t, e.wakes, before)
	d, err := e.s.Store.R.GetDelivery(ctx, id)
	require.NoError(t, err)
	require.Equal(t, int64(1), d.RedeliverRequested, "the request waits for the running attempt")
	require.Greater(t, d.LeaseUntilUnixMs, time.Now().UnixMilli(), "the running attempt keeps its lease")

	e.expect(e.do("DELETE", hook, nil, "auth", noah, "If-Match", etag), 403, "forbidden")
	e.expect(e.do("DELETE", hook, nil, "auth", ava, "If-Match", `"stale"`), 412, "precondition-failed")
	e.expect(e.do("DELETE", hook, nil, "auth", ava, "If-Match", etag), 204)
	_, err = e.s.Store.R.GetDelivery(ctx, id)
	require.ErrorIs(t, err, sql.ErrNoRows, "deliveries go with their subscription")
	e.expect(e.do("POST", hook+"/deliveries/"+id+"/redeliver", nil, "auth", ava), 404, "not-found")
}
