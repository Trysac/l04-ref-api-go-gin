package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

const apiBase = "/api/v1"

var (
	staffRoles = []string{"staff", "owner"}
	ownerRole  = []string{"owner"}
)

func newID() string { return uuid.Must(uuid.NewV7()).String() }

// txState collects what a write transaction did that matters after the commit.
type txState struct {
	emitted bool
	subs    map[string][]db.WebhookSubscription // active subscriptions per org, read once per tx (C6)
}

// tx runs fn in the writer transaction (ADR 0002). Problems roll back; the dispatcher is woken
// after a commit that created deliveries. On PostgreSQL the first read of the organization
// (member) locks its row, so the mutations of one organization serialize (ADR 0007).
func (s *Server) tx(r *req, fn func(q store.Queries, st *txState) (*reply, error)) (*reply, error) {
	var out *reply
	var st *txState
	err := s.Store.Write(r.ctx(), func(q store.Queries) error {
		st = &txState{} // fresh on every attempt: PostgreSQL reruns a transaction that lost a deadlock
		rep, err := fn(q, st)
		out = rep
		return err
	})
	if err != nil {
		return nil, err
	}
	if st.emitted {
		s.Wake()
	}
	return out, nil
}

func notFoundIf(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound()
	}
	return err
}

// member is spec §3.1 step 2 for the organization: 404 unless the caller is a member (RN-11).
func (s *Server) member(ctx context.Context, q store.Queries, r *req, orgID string) (db.Organization, db.GetMembershipRow, error) {
	org, err := q.GetOrg(ctx, orgID)
	if err != nil {
		return org, db.GetMembershipRow{}, notFoundIf(err)
	}
	me, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: orgID, UserID: r.userID})
	return org, me, notFoundIf(err)
}

// bookingMember is member for booking mutations (ADR 0008): on PostgreSQL it takes a shared lock
// on the organization, so bookings of different events run in parallel; each then locks its
// event (GetEvent inside a write transaction). Organization-wide mutations use member, whose
// exclusive lock still waits for them.
func (s *Server) bookingMember(ctx context.Context, q store.Queries, r *req, orgID string) (db.Organization, db.GetMembershipRow, error) {
	org, err := q.GetOrgForShare(ctx, orgID)
	if err != nil {
		return org, db.GetMembershipRow{}, notFoundIf(err)
	}
	me, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: orgID, UserID: r.userID})
	return org, me, notFoundIf(err)
}

// lockedBooking re-reads a booking after its event is locked (ADR 0008): the first read may
// predate a concurrent cancel or check-in that committed while this transaction waited.
func (s *Server) lockedBooking(ctx context.Context, q store.Queries, b db.Booking) (db.Booking, db.Event, error) {
	e, err := q.GetEvent(ctx, b.EventID)
	if err != nil {
		return b, e, err
	}
	b, err = q.GetBooking(ctx, b.ID)
	return b, e, err
}

func requireRole(me db.GetMembershipRow, roles []string) error {
	if !slices.Contains(roles, me.Role) {
		return errForbidden()
	}
	return nil
}

// visibleEvent: unknown, foreign, or a draft for a member → 404.
func (s *Server) visibleEvent(ctx context.Context, q store.Queries, me db.GetMembershipRow, id string) (db.Event, error) {
	e, err := q.GetEvent(ctx, id)
	if err != nil {
		return e, notFoundIf(err)
	}
	if e.OrgID != me.OrgID || (e.Status == "draft" && me.Role == "member") {
		return e, errNotFound()
	}
	return e, nil
}

// visibleBooking: unknown, foreign, or another member's booking for a member → 404 (RN-07).
func (s *Server) visibleBooking(ctx context.Context, q store.Queries, r *req, me db.GetMembershipRow, id string) (db.Booking, error) {
	b, err := q.GetBooking(ctx, id)
	if err != nil {
		return b, notFoundIf(err)
	}
	if b.OrgID != me.OrgID || (me.Role == "member" && b.UserID != r.userID) {
		return b, errNotFound()
	}
	return b, nil
}

const maxETagHeader = 128

// ifMatch is RN-09 / spec §3.4: missing → 428, stale → 412 (evaluated after the body is valid).
func ifMatch(r *req, current string) error {
	h, present := r.header("If-Match")
	if present && (len(h) < 1 || len(h) > maxETagHeader) {
		return malformed("If-Match", "length")
	}
	if !present || strings.TrimSpace(h) == "" {
		return problem("precondition-required")
	}
	for _, t := range strings.Split(h, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == current {
			return nil
		}
	}
	return problem("precondition-failed")
}

// audit appends an AuditEntry (RN-12); system=true records a null actor (promotions).
func (s *Server) audit(ctx context.Context, q store.Queries, r *req, orgID, action, resourceType, resourceID string, patch any, system bool) error {
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	actor := sql.NullString{String: r.userID, Valid: !system && r.userID != ""}
	return q.InsertAudit(ctx, db.InsertAuditParams{
		ID: newID(), OrgID: orgID, At: s.storeNow(), ActorID: actor, Action: action,
		ResourceType: resourceType, ResourceID: resourceID, Patch: string(raw), TraceID: r.traceID,
	})
}

// emit writes the outbox rows of one change in the same transaction (spec §3.6): one delivery
// per active subscription of the organization that listens to eventType.
func (s *Server) emit(ctx context.Context, q store.Queries, r *req, st *txState, orgID, eventType, resourceID string, data map[string]any) error {
	subs, cached := st.subs[orgID]
	if !cached {
		var err error
		if subs, err = q.ActiveWebhooks(ctx, orgID); err != nil {
			return err
		}
		if st.subs == nil {
			st.subs = map[string][]db.WebhookSubscription{}
		}
		st.subs[orgID] = subs
	}
	payloadID := newID()
	var body []byte
	var err error
	for _, w := range subs {
		var events []string
		_ = json.Unmarshal([]byte(w.Events), &events)
		if !slices.Contains(events, eventType) {
			continue
		}
		if body == nil {
			envelope := map[string]any{
				"id": payloadID, "type": eventType, "occurredAt": wireTS(s.storeNow()),
				"orgId": orgID, "data": data,
			}
			if body, err = json.Marshal(envelope); err != nil {
				return err
			}
		}
		if err := q.CreateDelivery(ctx, db.CreateDeliveryParams{
			ID: newID(), WebhookID: w.ID, OrgID: orgID, EventType: eventType, PayloadID: payloadID,
			ResourceID: resourceID, Body: body, TraceID: r.traceID,
			NextAttemptAt: sql.NullString{String: s.storeNow(), Valid: true},
			DueUnixMs:     realNow().UnixMilli(), CreatedAt: s.storeNow(),
		}); err != nil {
			return err
		}
		st.emitted = true
	}
	return nil
}

// ---------------------------------------------------------------- pagination (spec §3.3)

func limit(r *req) (int, error) {
	raw, ok := r.query["limit"]
	if !ok {
		return 20, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 || strings.TrimLeft(raw, "0123456789") != "" {
		return 0, malformed("limit", "range")
	}
	return n, nil
}

type cursorPayload struct {
	S string `json:"s"`
	O int    `json:"o"`
}

// bound is the listing a cursor belongs to: its scope plus every filter, so a cursor of another
// listing or of other filters is 400 invalid-cursor.
func bound(r *req, scope string) string {
	keys := make([]string, 0, len(r.query))
	for k := range r.query {
		if k != "limit" && k != "cursor" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var filters strings.Builder
	for _, k := range keys {
		filters.WriteString(k + "=" + r.query[k] + "&")
	}
	return scope + "?" + filters.String()
}

// page slices items behind an HMAC-signed opaque cursor bound to the listing and its filters,
// so a cursor of another listing (or a tampered one) is 400 invalid-cursor.
func page[T any](s *Server, r *req, scope string, items []T, render func([]T) ([]map[string]any, error)) (map[string]any, error) {
	n, err := limit(r)
	if err != nil {
		return nil, err
	}
	bound := bound(r, scope)
	offset := 0
	if raw, present := r.query["cursor"]; present {
		var c cursorPayload
		payload := s.signer.Verify(raw)
		if payload == nil || json.Unmarshal(payload, &c) != nil || c.S != bound || c.O < 0 {
			return nil, problem("invalid-cursor")
		}
		offset = c.O
	}
	end := min(offset+n, len(items))
	chunk := []T{}
	if offset < len(items) {
		chunk = items[offset:end]
	}
	data, err := render(chunk)
	if err != nil {
		return nil, err
	}
	var next any
	if offset+n < len(items) {
		raw, _ := json.Marshal(cursorPayload{S: bound, O: offset + n})
		next = s.signer.Sign(raw)
	}
	return map[string]any{"data": data, "nextCursor": next}, nil
}

// pageKey is the position of a row in a keyset listing (ADR 0011): its sort timestamp, if the
// listing sorts by one, and its creation sequence.
type pageKey struct {
	T string `json:"t,omitempty"`
	Q int64  `json:"q"`
}

// firstStamp sorts before every stored timestamp (both engines): the key before the first row of
// a listing in (created_at, seq) order.
const firstStamp = "0001-01-01T00:00:00Z"

type keyCursor struct {
	S string   `json:"s"`
	K *pageKey `json:"k"`
}

// keyPage is page for listings that grow without bound (an event's bookings, deliveries, the
// audit): the database returns only the rows after the cursor's key, at most limit + 1, instead
// of the whole listing being read and sliced. The cursor stays opaque, signed and bound to the
// listing and its filters (spec §3.3); first is the key before the first row.
func keyPage[T any](s *Server, r *req, scope string, first pageKey, fetch func(after pageKey, n int64) ([]T, error),
	key func(T) pageKey, render func([]T) ([]map[string]any, error),
) (map[string]any, error) {
	n, err := limit(r)
	if err != nil {
		return nil, err
	}
	bound := bound(r, scope)
	after := first
	if raw, present := r.query["cursor"]; present {
		var c keyCursor
		payload := s.signer.Verify(raw)
		if payload == nil || json.Unmarshal(payload, &c) != nil || c.S != bound || c.K == nil {
			return nil, problem("invalid-cursor")
		}
		after = *c.K
	}
	rows, err := fetch(after, int64(n)+1)
	if err != nil {
		return nil, err
	}
	var next any
	if len(rows) > n {
		rows = rows[:n]
		k := key(rows[n-1])
		raw, _ := json.Marshal(keyCursor{S: bound, K: &k})
		next = s.signer.Sign(raw)
	}
	data, err := render(rows)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": data, "nextCursor": next}, nil
}

var uuidRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func enumParam(r *req, name string, allowed ...string) (string, bool, error) {
	v, present := r.query[name]
	if present && !slices.Contains(allowed, v) {
		return "", false, malformed(name, "enum")
	}
	return v, present, nil
}

func uuidParam(r *req, name string) (string, bool, error) {
	v, present := r.query[name]
	if present && !uuidRe.MatchString(v) {
		return "", false, malformed(name, "format")
	}
	return strings.ToLower(v), present, nil
}

func mapsOf[T any](items []T, f func(T) map[string]any) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, f(it))
	}
	return out, nil
}
