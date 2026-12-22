package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

const (
	idempotencyTTL = 24 * time.Hour
	inFlightTTL    = 30 * time.Second // lease of the Redis marker (sheet §3)
)

var bookingStatuses = []string{"confirmed", "waitlisted", "cancelled", "checked_in"}

func listEventBookings(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	e, err := s.visibleEvent(r.ctx(), q, me, r.g.Param("eventId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, staffRoles); err != nil {
		return nil, err
	}
	status, hasStatus, err := enumParam(r, "status", bookingStatuses...)
	if err != nil {
		return nil, err
	}
	p, err := keyPage(s, r, "bookings:"+e.ID, pageKey{T: firstStamp},
		func(after pageKey, n int64) ([]db.Booking, error) {
			return q.ListEventBookingsPage(r.ctx(), db.ListEventBookingsPageParams{
				EventID: e.ID, Status: sql.NullString{String: status, Valid: hasStatus},
				AfterCreatedAt: after.T, AfterSeq: after.Q, MaxRows: n,
			})
		},
		func(b db.Booking) pageKey { return pageKey{T: b.CreatedAt, Q: b.Seq} },
		func(xs []db.Booking) ([]map[string]any, error) { return bookingsWire(r.ctx(), q, xs) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func replayReply(rec db.IdempotencyRecord) *reply {
	media := "application/json"
	if rec.Status >= 400 {
		media = "application/problem+json"
	}
	rep := &reply{status: int(rec.Status), raw: rec.ResponseBody, media: media,
		headers: map[string]string{"Idempotency-Replayed": "true"}}
	if rec.Location.Valid {
		rep.headers["Location"] = rec.Location.String
	}
	if rec.ContentLanguage.Valid {
		rep.headers["Content-Language"] = rec.ContentLanguage.String
	}
	return rep
}

// recorded returns the unexpired record of (user, key), deleting an expired one.
func (s *Server) recorded(ctx context.Context, q store.Queries, user, key string) (*db.IdempotencyRecord, error) {
	rec, err := q.GetIdempotency(ctx, db.GetIdempotencyParams{UserID: user, IdemKey: key})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !domain.ParseStore(rec.ExpiresAt).After(s.now()) {
		return nil, nil // expired: treated as absent, replaced on insert
	}
	return &rec, nil
}

// createBooking is RN-01..RN-05. Precedence: 404 (org, event) → 400 key → 400 body → 422 body →
// 422 idempotency-mismatch → 409 (spec §3.1, §3.3).
func createBooking(s *Server, r *req) (*reply, error) {
	ctx := r.ctx()
	_, me, err := s.member(ctx, s.Store.R, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if _, err := s.visibleEvent(ctx, s.Store.R, me, r.g.Param("eventId")); err != nil {
		return nil, err
	}
	rawKey, _ := r.header("Idempotency-Key")
	key := strings.ToLower(strings.TrimSpace(rawKey))
	if !uuidRe.MatchString(key) {
		return nil, problem("idempotency-key-required")
	}
	if _, err := r.json(); err != nil {
		return nil, err
	}
	data, err := s.validated(r, "BookingCreate")
	if err != nil {
		return nil, err
	}
	hash := security.SHA256Hex(canonical(map[string]any(data)))
	check := func(q store.Queries) (*reply, error) {
		rec, err := s.recorded(ctx, q, me.UserID, key)
		if err != nil || rec == nil {
			return nil, err
		}
		if rec.BodyHash != hash {
			return nil, problem("idempotency-mismatch")
		}
		return replayReply(*rec), nil
	}
	if rep, err := check(s.Store.R); rep != nil || err != nil {
		return rep, err
	}
	claimed, err := s.Redis.ClaimInFlight(ctx, me.UserID, key, inFlightTTL)
	if err != nil {
		// Redis down: proceed; the record is re-checked inside the single write transaction,
		// which still yields exactly one booking (ADR 0003).
		slog.Warn("idempotency marker unavailable", "error", err)
		claimed = true
	}
	if !claimed { // another request with this key is running, or has just finished
		if rep, err := check(s.Store.R); rep != nil || err != nil {
			return rep, err
		}
		return nil, problem("idempotency-in-progress")
	}
	defer s.Redis.ReleaseInFlight(context.WithoutCancel(ctx), me.UserID, key)
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		// Lock the event first (organization shared, event exclusive on PostgreSQL, ADR 0008), then
		// re-check the record: a concurrent transaction with this key on this event has committed.
		// The same key on another event is caught by the unique (user, key) record below.
		_, me, err := s.bookingMember(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		e, eventErr := s.visibleEvent(ctx, q, me, r.g.Param("eventId"))
		if rep, err := check(q); rep != nil || err != nil {
			return rep, err
		}
		if eventErr != nil {
			return nil, eventErr
		}
		rep, perr := s.book(ctx, q, r, st, e, me.UserID, data.int("seats", 1))
		if perr != nil {
			var p *Problem
			if !errors.As(perr, &p) {
				return nil, perr
			}
			// Business rejections are 409 and recorded, so replays answer them too (RN-05).
			rep = s.problemReply(p, r)
		}
		rec := db.InsertIdempotencyParams{UserID: me.UserID, IdemKey: key, BodyHash: hash, Status: int64(rep.status),
			ResponseBody: rep.raw, ExpiresAt: domain.FormatStore(s.now().Add(idempotencyTTL))}
		if loc := rep.headers["Location"]; loc != "" {
			rec.Location = sql.NullString{String: loc, Valid: true}
		}
		if lang := rep.headers["Content-Language"]; lang != "" {
			rec.ContentLanguage = sql.NullString{String: lang, Valid: true}
		}
		if err := q.DeleteIdempotency(ctx, db.DeleteIdempotencyParams{UserID: me.UserID, IdemKey: key, Now: s.storeNow()}); err != nil {
			return nil, err
		}
		if err := q.InsertIdempotency(ctx, rec); err != nil {
			if uniqueViolation(err) { // another transaction recorded this key first: the client retries
				return nil, problem("idempotency-in-progress")
			}
			return nil, err
		}
		return rep, nil
	})
}

// book applies RN-01, RN-02 and RN-03 with the conditional UPDATEs of ADR 0001.
func (s *Server) book(ctx context.Context, q store.Queries, r *req, st *txState, e db.Event, userID string, seats int64) (*reply, error) {
	if !domain.Bookable(e.Status, domain.ParseStore(e.StartAt), s.now()) {
		return nil, problem("event-not-bookable")
	}
	if active, err := q.HasActiveBooking(ctx, db.HasActiveBookingParams{EventID: e.ID, UserID: userID}); err != nil {
		return nil, err
	} else if active {
		return nil, problem("booking-exists")
	}
	status := domain.Confirmed
	if _, err := q.ReserveSeats(ctx, db.ReserveSeatsParams{Seats: seats, ID: e.ID}); errors.Is(err, sql.ErrNoRows) {
		status = domain.Waitlisted
		if _, err := q.ReserveWaitlist(ctx, db.ReserveWaitlistParams{Seats: seats, ID: e.ID}); errors.Is(err, sql.ErrNoRows) {
			s.metrics.booking("full")
			return nil, problem("event-full")
		} else if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	now := s.storeNow()
	b := db.Booking{ID: newID(), OrgID: e.OrgID, EventID: e.ID, UserID: userID, Seats: seats, Status: status,
		CreatedAt: now, UpdatedAt: now}
	if err := q.CreateBooking(ctx, db.CreateBookingParams{ID: b.ID, OrgID: b.OrgID, EventID: b.EventID,
		UserID: b.UserID, Seats: b.Seats, Status: b.Status, CreatedAt: now, UpdatedAt: now}); err != nil {
		if uniqueViolation(err) { // the partial unique index caught a concurrent RN-02 (review A3)
			return nil, problem("booking-exists")
		}
		return nil, err
	}
	b, err := q.GetBooking(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	wire, err := bookingWire(ctx, q, b)
	if err != nil {
		return nil, err
	}
	if err := s.audit(ctx, q, r, e.OrgID, "booking.create", "booking", b.ID, domain.CreationPatch(wire), false); err != nil {
		return nil, err
	}
	if err := s.emit(ctx, q, r, st, e.OrgID, "booking."+status, b.ID, map[string]any{"booking": wire}); err != nil {
		return nil, err
	}
	s.metrics.booking(status)
	raw, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	return &reply{status: 201, raw: raw, media: "application/json",
		headers: map[string]string{"Location": apiBase + "/orgs/" + e.OrgID + "/bookings/" + b.ID}}, nil
}

func exportCSV(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	ctx := r.ctx()
	_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	e, err := s.visibleEvent(ctx, q, me, r.g.Param("eventId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, staffRoles); err != nil {
		return nil, err
	}
	bookings, err := q.ListEventBookings(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	var rows [][]string
	users := map[string]db.User{}
	for _, b := range bookings {
		if !domain.Seated(b.Status) {
			continue
		}
		u, cached := users[b.UserID]
		if !cached {
			if u, err = q.GetUser(ctx, b.UserID); err != nil {
				return nil, err
			}
			users[b.UserID] = u
		}
		checked := ""
		if b.CheckedInAt.Valid {
			checked = wireTS(b.CheckedInAt.String)
		}
		rows = append(rows, []string{b.ID, u.DisplayName, u.Email, strconv.FormatInt(b.Seats, 10), b.Status, wireTS(b.CreatedAt), checked})
	}
	return &reply{status: 200, raw: []byte(domain.RenderCSV(rows)), media: "text/csv; charset=utf-8",
		headers: map[string]string{"Content-Disposition": `attachment; filename="attendees-` + e.ID + `.csv"`,
			"Cache-Control": "no-store"}}, nil
}

func getBooking(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	b, err := s.visibleBooking(r.ctx(), q, r, me, r.g.Param("bookingId"))
	if err != nil {
		return nil, err
	}
	wire, err := bookingWire(r.ctx(), q, b)
	if err != nil {
		return nil, err
	}
	return ok(200, wire), nil
}

func cancelBooking(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.bookingMember(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		b, err := s.visibleBooking(ctx, q, r, me, r.g.Param("bookingId"))
		if err != nil {
			return nil, err
		}
		b, e, err := s.lockedBooking(ctx, q, b)
		if err != nil {
			return nil, err
		}
		if b.Status == domain.Cancelled || b.Status == domain.CheckedIn {
			return nil, problem("invalid-transition")
		}
		if me.Role == "member" && !domain.MemberCancellationOpen(s.now(), domain.ParseStore(e.StartAt), e.CancellationWindowMinutes) {
			return nil, problem("cancellation-window-closed")
		}
		freed := b.Status == domain.Confirmed
		if err := s.cancelOne(ctx, q, r, st, b); err != nil {
			return nil, err
		}
		if freed {
			if err := s.promote(ctx, q, r, st, e.ID); err != nil {
				return nil, err
			}
		}
		if b, err = q.GetBooking(ctx, b.ID); err != nil {
			return nil, err
		}
		wire, err := bookingWire(ctx, q, b)
		if err != nil {
			return nil, err
		}
		return ok(200, wire), nil
	})
}

func checkIn(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.bookingMember(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		b, err := s.visibleBooking(ctx, q, r, me, r.g.Param("bookingId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, staffRoles); err != nil {
			return nil, err
		}
		b, e, err := s.lockedBooking(ctx, q, b)
		if err != nil {
			return nil, err
		}
		if b.Status != domain.Confirmed {
			return nil, problem("invalid-transition")
		}
		if !domain.CheckInOpen(s.now(), domain.ParseStore(e.StartAt), domain.ParseStore(e.EndAt)) {
			return nil, problem("check-in-window-closed")
		}
		before, err := bookingWire(ctx, q, b)
		if err != nil {
			return nil, err
		}
		now := s.storeNow()
		if err := q.SetBookingStatus(ctx, db.SetBookingStatusParams{Status: domain.CheckedIn, UpdatedAt: now,
			CancelledAt: b.CancelledAt, CheckedInAt: sql.NullString{String: now, Valid: true}, ID: b.ID}); err != nil {
			return nil, err
		}
		if b, err = q.GetBooking(ctx, b.ID); err != nil {
			return nil, err
		}
		after, err := bookingWire(ctx, q, b)
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "booking.check_in", "booking", b.ID, domain.Diff(before, after, ""), false); err != nil {
			return nil, err
		}
		if err := s.emit(ctx, q, r, st, me.OrgID, "booking.checked_in", b.ID, map[string]any{"booking": after}); err != nil {
			return nil, err
		}
		return ok(200, after), nil
	})
}

func listMyBookings(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	status, hasStatus, err := enumParam(r, "status", bookingStatuses...)
	if err != nil {
		return nil, err
	}
	all, err := q.ListUserBookings(r.ctx(), db.ListUserBookingsParams{OrgID: me.OrgID, UserID: r.userID})
	if err != nil {
		return nil, err
	}
	items := all[:0:0]
	for _, b := range all {
		if !hasStatus || b.Status == status {
			items = append(items, b)
		}
	}
	p, err := page(s, r, "mybookings:"+me.OrgID+":"+r.userID, items, func(xs []db.Booking) ([]map[string]any, error) {
		return bookingsWire(r.ctx(), q, xs)
	})
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

// uniqueViolation recognizes a unique-constraint error of SQLite or PostgreSQL (SQLSTATE 23505).
func uniqueViolation(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "23505") ||
		strings.Contains(msg, "duplicate key value")
}
