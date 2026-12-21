package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// Wire representations (OpenAPI component schemas). They are maps so the same value feeds the
// response, the audit JSON Patch (RN-12) and the webhook envelope.

func wireTS(stored string) string { return domain.FormatWire(domain.ParseStore(stored)) }

func wireNullTS(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return wireTS(v.String)
}

func nullable(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}

func ns(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *p, Valid: true}
}

// etag is the strong ETag derived only from id and version (spec §3.4).
func etag(id string, version int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d", id, version))
	return `"` + hex.EncodeToString(sum[:])[:16] + `"`
}

func userWire(u db.User) map[string]any {
	return map[string]any{"id": u.ID, "email": u.Email, "displayName": u.DisplayName, "locale": u.Locale}
}

func orgWire(o db.Organization) map[string]any {
	return map[string]any{"id": o.ID, "name": o.Name, "slug": o.Slug, "locale": o.Locale, "createdAt": wireTS(o.CreatedAt)}
}

func memberWire(m db.GetMembershipRow) map[string]any {
	return map[string]any{
		"orgId": m.OrgID, "userId": m.UserID, "role": m.Role, "displayName": m.DisplayName,
		"email": m.Email, "version": m.Version, "createdAt": wireTS(m.CreatedAt),
	}
}

func venueWire(v db.Venue) map[string]any {
	return map[string]any{
		"id": v.ID, "orgId": v.OrgID, "name": v.Name, "address": nullable(v.Address),
		"timezone": v.Timezone, "version": v.Version, "createdAt": wireTS(v.CreatedAt),
		"updatedAt": wireTS(v.UpdatedAt),
	}
}

func (s *Server) eventStatus(e db.Event) string {
	return domain.WireStatus(e.Status, domain.ParseStore(e.EndAt), s.now())
}

func (s *Server) eventWire(e db.Event) map[string]any {
	var desc any
	if e.Description.Valid {
		desc = e.Description.String
	}
	return map[string]any{
		"id": e.ID, "orgId": e.OrgID, "venueId": e.VenueID, "title": e.Title, "description": desc,
		"start": wireTS(e.StartAt), "end": wireTS(e.EndAt), "capacity": e.Capacity,
		"waitlistEnabled": e.WaitlistEnabled == 1, "cancellationWindowMinutes": e.CancellationWindowMinutes,
		"status": s.eventStatus(e), "seatsTaken": e.SeatsTaken, "waitlistTaken": e.WaitlistTaken,
		"version": e.Version, "createdAt": wireTS(e.CreatedAt), "updatedAt": wireTS(e.UpdatedAt),
	}
}

func (s *Server) availabilityWire(e db.Event) map[string]any {
	return map[string]any{
		"eventId": e.ID, "status": s.eventStatus(e), "capacity": e.Capacity,
		"seatsTaken": e.SeatsTaken, "seatsAvailable": max(0, e.Capacity-e.SeatsTaken),
		"waitlistEnabled":  e.WaitlistEnabled == 1,
		"waitlistCapacity": domain.WaitlistCapacity(e.Capacity, e.WaitlistEnabled == 1),
		"waitlistTaken":    e.WaitlistTaken, "version": e.Version,
	}
}

func availabilityETag(a map[string]any) string {
	key := fmt.Sprintf("%v:%v:%v:%v:%v", a["eventId"], a["version"], a["seatsTaken"], a["waitlistTaken"], a["status"])
	sum := sha256.Sum256([]byte(key))
	return `"` + hex.EncodeToString(sum[:])[:16] + `"`
}

// positions maps waitlisted booking ids of an event to their 1-based FIFO position.
func positions(ctx context.Context, q store.Queries, eventID string) (map[string]int64, error) {
	waiting, err := q.Waitlist(ctx, eventID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(waiting))
	for i, b := range waiting {
		out[b.ID] = int64(i + 1)
	}
	return out, nil
}

func bookingWireAt(b db.Booking, pos map[string]int64) map[string]any {
	var position any
	if p, ok := pos[b.ID]; ok && b.Status == domain.Waitlisted {
		position = p
	}
	return map[string]any{
		"id": b.ID, "orgId": b.OrgID, "eventId": b.EventID, "userId": b.UserID, "seats": b.Seats,
		"status": b.Status, "waitlistPosition": position, "createdAt": wireTS(b.CreatedAt),
		"updatedAt": wireTS(b.UpdatedAt), "cancelledAt": wireNullTS(b.CancelledAt),
		"checkedInAt": wireNullTS(b.CheckedInAt),
	}
}

func bookingWire(ctx context.Context, q store.Queries, b db.Booking) (map[string]any, error) {
	pos := map[string]int64{}
	if b.Status == domain.Waitlisted {
		p, err := positions(ctx, q, b.EventID)
		if err != nil {
			return nil, err
		}
		pos = p
	}
	return bookingWireAt(b, pos), nil
}

// bookingsWire renders several bookings computing each event's waitlist once.
func bookingsWire(ctx context.Context, q store.Queries, items []db.Booking) ([]map[string]any, error) {
	cache := map[string]map[string]int64{}
	out := make([]map[string]any, 0, len(items))
	for _, b := range items {
		pos, ok := cache[b.EventID]
		if !ok {
			p, err := positions(ctx, q, b.EventID)
			if err != nil {
				return nil, err
			}
			cache[b.EventID], pos = p, p
		}
		out = append(out, bookingWireAt(b, pos))
	}
	return out, nil
}

func webhookWire(w db.WebhookSubscription) map[string]any {
	var events []string
	_ = json.Unmarshal([]byte(w.Events), &events)
	return map[string]any{
		"id": w.ID, "orgId": w.OrgID, "url": w.Url, "events": events,
		"description": nullable(w.Description), "active": w.Active == 1, "version": w.Version,
		"createdAt": wireTS(w.CreatedAt),
	}
}

func deliveryWire(d db.WebhookDelivery) map[string]any {
	var status any
	if d.ResponseStatus.Valid {
		status = d.ResponseStatus.Int64
	}
	return map[string]any{
		"id": d.ID, "webhookId": d.WebhookID, "eventType": d.EventType, "payloadId": d.PayloadID,
		"status": d.Status, "attempts": d.Attempts, "responseStatus": status,
		"lastAttemptAt": wireNullTS(d.LastAttemptAt), "nextAttemptAt": wireNullTS(d.NextAttemptAt),
		"createdAt": wireTS(d.CreatedAt),
	}
}

func auditWire(a db.AuditEntry) map[string]any {
	var patch any
	_ = json.Unmarshal([]byte(a.Patch), &patch)
	return map[string]any{
		"id": a.ID, "at": wireTS(a.At), "actorId": nullable(a.ActorID), "action": a.Action,
		"resourceType": a.ResourceType, "resourceId": a.ResourceID, "patch": patch, "traceId": a.TraceID,
	}
}

// storeNow is the business clock as stored text.
func (s *Server) storeNow() string { return domain.FormatStore(s.now()) }

// realNow is the real clock (webhook back-off, spec §3.8).
func realNow() time.Time { return time.Now().UTC() }
