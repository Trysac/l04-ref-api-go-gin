package api

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// Spec 2.0 (RN-15, issue #3): membership is by invitation, and the invitation never reveals
// whether an email has an account. addMember never reads the users table.

// invitationTTL is the life of an invitation on the business clock (RN-15.2).
const invitationTTL = 7 * 24 * time.Hour

var invitationStatuses = []string{"pending", "accepted", "revoked", "expired"}

// invitationStatus is the wire status: a pending invitation whose expiresAt is not after now
// is expired (derived, never stored).
func invitationStatus(status, expiresAt string, now time.Time) string {
	if status == "pending" && !domain.ParseStore(expiresAt).After(now) {
		return "expired"
	}
	return status
}

// invitationWire is the Invitation schema: nothing in it depends on the account behind the email.
func invitationWire(i db.Invitation, now time.Time) map[string]any {
	return map[string]any{
		"id": i.ID, "orgId": i.OrgID, "email": i.Email, "role": i.Role,
		"status":    invitationStatus(i.Status, i.ExpiresAt, now),
		"createdAt": wireTS(i.CreatedAt), "expiresAt": wireTS(i.ExpiresAt),
	}
}

func invitationReply(i db.Invitation, now time.Time) *reply {
	return ok(202, invitationWire(i, now), "Location", apiBase+"/orgs/"+i.OrgID+"/invitations/"+i.ID)
}

// addMember (RN-15.1-4): 404 → 403 → 400 → 422, then the pending invitation of (org, email)
// or a new one. Always 202, whatever the email; no ETag.
func addMember(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "MembershipCreate")
		if err != nil {
			return nil, err
		}
		email := strings.ToLower(data.str("email"))
		now := s.now()
		current, err := q.PendingInvitation(ctx, db.PendingInvitationParams{OrgID: me.OrgID, Email: email, Now: domain.FormatStore(now)})
		if err == nil {
			return invitationReply(current, now), nil // a repeat: same id, role unchanged, not audited
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		inv := db.Invitation{ID: newID(), OrgID: me.OrgID, Email: email, Role: data.str("role"), Status: "pending",
			CreatedAt: domain.FormatStore(now), ExpiresAt: domain.FormatStore(now.Add(invitationTTL))}
		if err := q.CreateInvitation(ctx, db.CreateInvitationParams{ID: inv.ID, OrgID: inv.OrgID, Email: inv.Email,
			Role: inv.Role, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt}); err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "invitation.create", "invitation", inv.ID,
			domain.CreationPatch(invitationWire(inv, now)), false); err != nil {
			return nil, err
		}
		return invitationReply(inv, now), nil
	})
}

// listInvitations (RN-15.5): owner only, newest first, optional ?status= on the wire status.
func listInvitations(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	status, hasStatus, err := enumParam(r, "status", invitationStatuses...)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListOrgInvitations(r.ctx(), me.OrgID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	items := make([]db.Invitation, 0, len(rows))
	for _, i := range rows {
		if !hasStatus || invitationStatus(i.Status, i.ExpiresAt, now) == status {
			items = append(items, i)
		}
	}
	p, err := page(s, r, "invitations:"+me.OrgID, items, func(xs []db.Invitation) ([]map[string]any, error) {
		return mapsOf(xs, func(i db.Invitation) map[string]any { return invitationWire(i, now) })
	})
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

// revokeInvitation (RN-15.5): unknown or foreign 404 → 403 → accepted 409; pending is revoked
// and audited; revoked or expired is an idempotent 204 with no audit entry.
func revokeInvitation(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		inv, err := q.GetInvitation(ctx, r.g.Param("invitationId"))
		if err != nil {
			return nil, notFoundIf(err)
		}
		if inv.OrgID != me.OrgID {
			return nil, errNotFound()
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		switch invitationStatus(inv.Status, inv.ExpiresAt, s.now()) {
		case "accepted":
			return nil, problem("invalid-transition")
		case "pending":
			if err := q.SetInvitationStatus(ctx, db.SetInvitationStatusParams{Status: "revoked", ID: inv.ID}); err != nil {
				return nil, err
			}
			patch := []map[string]any{{"op": "replace", "path": "/status", "value": "revoked"}}
			if err := s.audit(ctx, q, r, me.OrgID, "invitation.revoke", "invitation", inv.ID, patch, false); err != nil {
				return nil, err
			}
		}
		return ok(204, nil), nil
	})
}

// myInvitations are the caller's pending, unexpired invitations (email case-insensitive).
func myInvitations(s *Server, r *req, q store.Queries) ([]db.ListMyInvitationsRow, error) {
	u, err := q.GetUser(r.ctx(), r.userID)
	if err != nil {
		return nil, err
	}
	return q.ListMyInvitations(r.ctx(), db.ListMyInvitationsParams{Email: strings.ToLower(u.Email), Now: s.storeNow()})
}

// listMyInvitations (RN-15.6): the caller's pending, unexpired invitations, with orgName.
func listMyInvitations(s *Server, r *req) (*reply, error) {
	rows, err := myInvitations(s, r, s.Store.R)
	if err != nil {
		return nil, err
	}
	now := s.now()
	p, err := page(s, r, "myinvitations:"+r.userID, rows, func(xs []db.ListMyInvitationsRow) ([]map[string]any, error) {
		return mapsOf(xs, func(i db.ListMyInvitationsRow) map[string]any {
			wire := invitationWire(db.Invitation{ID: i.ID, OrgID: i.OrgID, Email: i.Email, Role: i.Role,
				Status: i.Status, CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt}, now)
			wire["orgName"] = i.OrgName
			return wire
		})
	})
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

// acceptInvitation (RN-15.6): anything but a pending, unexpired invitation addressed to the
// caller is 404; a caller already in the organization is 409 member-exists.
func acceptInvitation(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		id := strings.ToLower(r.g.Param("invitationId"))
		find := func() (*db.ListMyInvitationsRow, error) {
			mine, err := myInvitations(s, r, q)
			if err != nil {
				return nil, err
			}
			for i := range mine {
				if mine[i].ID == id {
					return &mine[i], nil
				}
			}
			return nil, errNotFound()
		}
		inv, err := find()
		if err != nil {
			return nil, err
		}
		// Lock the organization like every other mutation of it (ADR 0007) and read again: a
		// revoke or another accept may have committed meanwhile on another replica.
		if _, err := q.GetOrg(ctx, inv.OrgID); err != nil {
			return nil, notFoundIf(err)
		}
		if inv, err = find(); err != nil {
			return nil, err
		}
		if _, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: inv.OrgID, UserID: r.userID}); err == nil {
			return nil, problem("member-exists")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err := q.SetInvitationStatus(ctx, db.SetInvitationStatusParams{Status: "accepted", ID: inv.ID}); err != nil {
			return nil, err
		}
		if err := q.CreateMembership(ctx, db.CreateMembershipParams{OrgID: inv.OrgID, UserID: r.userID,
			Role: inv.Role, Version: 1, CreatedAt: s.storeNow()}); err != nil {
			return nil, err
		}
		m, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: inv.OrgID, UserID: r.userID})
		if err != nil {
			return nil, err
		}
		patch := []map[string]any{{"op": "replace", "path": "/status", "value": "accepted"}}
		if err := s.audit(ctx, q, r, inv.OrgID, "invitation.accept", "invitation", inv.ID, patch, false); err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, inv.OrgID, "membership.create", "membership", r.userID,
			domain.CreationPatch(memberWire(m)), false); err != nil {
			return nil, err
		}
		return memberReply(201, m, "Location", apiBase+"/orgs/"+inv.OrgID+"/members/"+r.userID), nil
	})
}
