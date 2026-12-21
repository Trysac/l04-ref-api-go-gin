package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

var eventStatuses = []string{"draft", "published", "cancelled", "finished"}

func (s *Server) eventReply(status int, e db.Event, headers ...string) *reply {
	return ok(status, s.eventWire(e), append([]string{"ETag", etag(e.ID, e.Version)}, headers...)...)
}

func timeParam(r *req, name string) (time.Time, bool, error) {
	v, present := r.query[name]
	if !present {
		return time.Time{}, false, nil
	}
	t, okParse := domain.ParseWire(v)
	if !okParse {
		return t, false, malformed(name, "format")
	}
	return t, true, nil
}

func listEvents(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	from, hasFrom, err := timeParam(r, "from")
	if err != nil {
		return nil, err
	}
	to, hasTo, err := timeParam(r, "to")
	if err != nil {
		return nil, err
	}
	venueID, hasVenue, err := uuidParam(r, "venueId")
	if err != nil {
		return nil, err
	}
	text, hasText := r.query["q"]
	if hasText && (len([]rune(text)) < 1 || len([]rune(text)) > 100) {
		return nil, malformed("q", "length")
	}
	status, hasStatus, err := enumParam(r, "status", eventStatuses...)
	if err != nil {
		return nil, err
	}
	all, err := q.ListOrgEvents(r.ctx(), me.OrgID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(text)
	selected := make([]db.Event, 0, len(all))
	for _, e := range all {
		start := domain.ParseStore(e.StartAt)
		switch {
		case e.Status == "draft" && me.Role == "member":
		case hasFrom && start.Before(from):
		case hasTo && !start.Before(to):
		case hasVenue && e.VenueID != venueID:
		case hasText && !strings.Contains(strings.ToLower(e.Title), needle):
		case hasStatus && s.eventStatus(e) != status:
		default:
			selected = append(selected, e)
		}
	}
	scope := "events:" + me.OrgID + ":" + map[bool]string{true: "member", false: "staff"}[me.Role == "member"]
	p, err := page(s, r, scope, selected, func(xs []db.Event) ([]map[string]any, error) { return mapsOf(xs, s.eventWire) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func createEvent(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "EventCreate")
		if err != nil {
			return nil, err
		}
		venue, err := q.GetVenue(ctx, strings.ToLower(data.str("venueId")))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err != nil || venue.OrgID != me.OrgID {
			return nil, invalid("/venueId", "venue_unknown") // issue #4
		}
		start, _ := domain.ParseWire(data.str("start"))
		end, _ := domain.ParseWire(data.str("end"))
		var errs []FieldError
		if !start.After(s.now()) {
			errs = append(errs, FieldError{"/start", "start_future"})
		}
		if !start.Before(end) {
			errs = append(errs, FieldError{"/end", "start_before_end"})
		}
		if len(errs) > 0 {
			return nil, &Problem{Code: "validation-failed", Errors: errs}
		}
		now := s.storeNow()
		wl := int64(0)
		if data.boolean("waitlistEnabled", false) {
			wl = 1
		}
		id := newID()
		if err := q.CreateEvent(ctx, db.CreateEventParams{
			ID: id, OrgID: me.OrgID, VenueID: venue.ID, Title: data.str("title"),
			Description: ns(data.nstr("description")), StartAt: domain.FormatStore(start),
			EndAt: domain.FormatStore(end), Capacity: data.int("capacity", 1), WaitlistEnabled: wl,
			CancellationWindowMinutes: data.int("cancellationWindowMinutes", 120), Status: "draft",
			Version: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return nil, err
		}
		e, err := q.GetEvent(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "event.create", "event", id, domain.CreationPatch(s.eventWire(e)), false); err != nil {
			return nil, err
		}
		return s.eventReply(201, e, "Location", apiBase+"/orgs/"+me.OrgID+"/events/"+id), nil
	})
}

func getEvent(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	e, err := s.visibleEvent(r.ctx(), q, me, r.g.Param("eventId"))
	if err != nil {
		return nil, err
	}
	return s.eventReply(200, e), nil
}

func (s *Server) editable(e db.Event) bool {
	st := s.eventStatus(e)
	return st == "draft" || st == "published"
}

func updateEvent(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		e, err := s.visibleEvent(ctx, q, me, r.g.Param("eventId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if _, err := r.json(); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "EventUpdate")
		if err != nil {
			return nil, err
		}
		start, end := domain.ParseStore(e.StartAt), domain.ParseStore(e.EndAt)
		if data.has("start") {
			start, _ = domain.ParseWire(data.str("start"))
		}
		if data.has("end") {
			end, _ = domain.ParseWire(data.str("end"))
		}
		if !start.Before(end) {
			field := "/start"
			if data.has("end") {
				field = "/end"
			}
			return nil, invalid(field, "start_before_end")
		}
		if err := ifMatch(r, etag(e.ID, e.Version)); err != nil {
			return nil, err
		}
		if !s.editable(e) {
			return nil, problem("event-not-editable")
		}
		capacity := data.int("capacity", e.Capacity)
		if capacity < e.SeatsTaken {
			return nil, problem("capacity-below-taken")
		}
		before := s.eventWire(e)
		desc := e.Description
		if data.has("description") {
			desc = ns(data.nstr("description"))
		}
		title := e.Title
		if data.has("title") {
			title = data.str("title")
		}
		wl := e.WaitlistEnabled
		if data.has("waitlistEnabled") {
			wl = map[bool]int64{true: 1, false: 0}[data.boolean("waitlistEnabled", false)]
		}
		params := db.UpdateEventParams{
			Title: title, Description: desc, StartAt: domain.FormatStore(start), EndAt: domain.FormatStore(end),
			Capacity: capacity, WaitlistEnabled: wl,
			CancellationWindowMinutes: data.int("cancellationWindowMinutes", e.CancellationWindowMinutes),
			UpdatedAt:                 s.storeNow(), ID: e.ID,
		}
		if params.Title == e.Title && params.Description == e.Description && params.StartAt == e.StartAt &&
			params.EndAt == e.EndAt && params.Capacity == e.Capacity && params.WaitlistEnabled == e.WaitlistEnabled &&
			params.CancellationWindowMinutes == e.CancellationWindowMinutes {
			return s.eventReply(200, e), nil // no-op: same version and ETag, no audit, no webhook (spec 1.1, #7)
		}
		if err := q.UpdateEvent(ctx, params); err != nil {
			return nil, err
		}
		if e, err = q.GetEvent(ctx, e.ID); err != nil {
			return nil, err
		}
		after := s.eventWire(e)
		if err := s.audit(ctx, q, r, me.OrgID, "event.update", "event", e.ID, domain.Diff(before, after, ""), false); err != nil {
			return nil, err
		}
		if err := s.emit(ctx, q, r, st, me.OrgID, "event.updated", e.ID, map[string]any{"event": after}); err != nil {
			return nil, err
		}
		if err := s.promote(ctx, q, r, st, e.ID); err != nil { // RN-06: a capacity raise frees seats
			return nil, err
		}
		if e, err = q.GetEvent(ctx, e.ID); err != nil {
			return nil, err
		}
		return s.eventReply(200, e), nil
	})
}

func publishEvent(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		e, err := s.visibleEvent(ctx, q, me, r.g.Param("eventId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if e.Status != "draft" || !domain.ParseStore(e.StartAt).After(s.now()) {
			return nil, problem("invalid-transition")
		}
		return s.setEventStatus(ctx, q, r, st, e, "published", "event.publish", "event.updated")
	})
}

func (s *Server) setEventStatus(ctx context.Context, q store.Queries, r *req, st *txState, e db.Event, status, action, hook string) (*reply, error) {
	before := s.eventWire(e)
	if err := q.SetEventStatus(ctx, db.SetEventStatusParams{Status: status, UpdatedAt: s.storeNow(), ID: e.ID}); err != nil {
		return nil, err
	}
	e, err := q.GetEvent(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	after := s.eventWire(e)
	if err := s.audit(ctx, q, r, e.OrgID, action, "event", e.ID, domain.Diff(before, after, ""), false); err != nil {
		return nil, err
	}
	if err := s.emit(ctx, q, r, st, e.OrgID, hook, e.ID, map[string]any{"event": after}); err != nil {
		return nil, err
	}
	return s.eventReply(200, e), nil
}

// cancelEvent is RN-10: cancel the event and every active booking in one transaction.
func cancelEvent(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		e, err := s.visibleEvent(ctx, q, me, r.g.Param("eventId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if !s.editable(e) {
			return nil, problem("invalid-transition")
		}
		bookings, err := q.ListEventBookings(ctx, e.ID)
		if err != nil {
			return nil, err
		}
		pos, err := positions(ctx, q, e.ID) // once, before any status changes (code review C6)
		if err != nil {
			return nil, err
		}
		for _, b := range bookingsBySeq(bookings) {
			if domain.CancelledWithEvent(b.Status) {
				if err := s.cancelOneAt(ctx, q, r, st, b, pos); err != nil {
					return nil, err
				}
			}
		}
		if e, err = q.GetEvent(ctx, e.ID); err != nil {
			return nil, err
		}
		return s.setEventStatus(ctx, q, r, st, e, "cancelled", "event.cancel", "event.cancelled")
	})
}

func getAvailability(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	e, err := s.visibleEvent(r.ctx(), q, me, r.g.Param("eventId"))
	if err != nil {
		return nil, err
	}
	data := s.availabilityWire(e)
	tag := availabilityETag(data)
	headers := []string{"ETag", tag, "Cache-Control", "no-cache"}
	if presented, present := r.header("If-None-Match"); present {
		if len(presented) < 1 || len(presented) > maxETagHeader {
			return nil, malformed("If-None-Match", "length")
		}
		for _, t := range strings.Split(presented, ",") {
			t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
			if t == tag || t == "*" {
				return ok(304, nil, headers...), nil
			}
		}
	}
	return ok(200, data, headers...), nil
}

// ---------------------------------------------------------------- shared booking mutations

func bookingsBySeq(items []db.Booking) []db.Booking {
	out := append([]db.Booking(nil), items...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Seq < out[j-1].Seq; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// cancelOne cancels one booking, frees its counters, audits and emits booking.cancelled.
func (s *Server) cancelOne(ctx context.Context, q store.Queries, r *req, st *txState, b db.Booking) error {
	pos, err := positions(ctx, q, b.EventID)
	if err != nil {
		return err
	}
	return s.cancelOneAt(ctx, q, r, st, b, pos)
}

// cancelOneAt is cancelOne with the event's waitlist positions computed by the caller.
func (s *Server) cancelOneAt(ctx context.Context, q store.Queries, r *req, st *txState, b db.Booking, pos map[string]int64) error {
	before := bookingWireAt(b, pos)
	seatsDelta, waitDelta := int64(0), int64(0)
	if domain.Seated(b.Status) {
		seatsDelta = -b.Seats
	} else if b.Status == domain.Waitlisted {
		waitDelta = -b.Seats
	}
	now := s.storeNow()
	if err := q.SetBookingStatus(ctx, db.SetBookingStatusParams{Status: domain.Cancelled, UpdatedAt: now,
		CancelledAt: sql.NullString{String: now, Valid: true}, CheckedInAt: b.CheckedInAt, ID: b.ID}); err != nil {
		return err
	}
	if err := q.AdjustCounters(ctx, db.AdjustCountersParams{SeatsDelta: seatsDelta, WaitlistDelta: waitDelta, ID: b.EventID}); err != nil {
		return err
	}
	b, err := q.GetBooking(ctx, b.ID)
	if err != nil {
		return err
	}
	after := bookingWireAt(b, nil) // cancelled: no position
	if err := s.audit(ctx, q, r, b.OrgID, "booking.cancel", "booking", b.ID, domain.Diff(before, after, ""), false); err != nil {
		return err
	}
	return s.emit(ctx, q, r, st, b.OrgID, "booking.cancelled", b.ID, map[string]any{"booking": after})
}

// promote is RN-06: confirm every waitlisted booking that fits, FIFO, audited with a null actor.
func (s *Server) promote(ctx context.Context, q store.Queries, r *req, st *txState, eventID string) error {
	e, err := q.GetEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if s.eventStatus(e) != domain.Published {
		return nil // no promotion once the event is finished or cancelled
	}
	waitlist, err := q.Waitlist(ctx, eventID)
	if err != nil {
		return err
	}
	candidates := make([]domain.Candidate, len(waitlist))
	byID := map[string]db.Booking{}
	fifo := map[string]int64{}
	for i, b := range waitlist {
		candidates[i] = domain.Candidate{ID: b.ID, Seats: b.Seats}
		byID[b.ID] = b
		fifo[b.ID] = int64(i + 1)
	}
	// Positions come from the FIFO order read once; each promotion shifts the ones behind it
	// by one, so the audit "before" stays exact without re-reading (code review C6).
	for promoted, id := range domain.SelectPromotions(e.Capacity-e.SeatsTaken, candidates) {
		b := byID[id]
		before := bookingWireAt(b, map[string]int64{b.ID: fifo[b.ID] - int64(promoted)})
		if err := q.SetBookingStatus(ctx, db.SetBookingStatusParams{Status: domain.Confirmed, UpdatedAt: s.storeNow(),
			CancelledAt: b.CancelledAt, CheckedInAt: b.CheckedInAt, ID: b.ID}); err != nil {
			return err
		}
		if err := q.AdjustCounters(ctx, db.AdjustCountersParams{SeatsDelta: b.Seats, WaitlistDelta: -b.Seats, ID: eventID}); err != nil {
			return err
		}
		b, err := q.GetBooking(ctx, id)
		if err != nil {
			return err
		}
		after := bookingWireAt(b, nil) // confirmed: no position
		if err := s.audit(ctx, q, r, b.OrgID, "booking.promote", "booking", b.ID, domain.Diff(before, after, ""), true); err != nil {
			return err
		}
		if err := s.emit(ctx, q, r, st, b.OrgID, "booking.promoted", b.ID, map[string]any{"booking": after}); err != nil {
			return err
		}
		s.metrics.booking("promoted")
	}
	return nil
}
