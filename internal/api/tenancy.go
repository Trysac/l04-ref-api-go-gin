package api

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// ---------------------------------------------------------------- organizations

func listOrgs(s *Server, r *req) (*reply, error) {
	orgs, err := s.Store.R.ListUserOrgs(r.ctx(), r.userID)
	if err != nil {
		return nil, err
	}
	p, err := page(s, r, "orgs", orgs, func(xs []db.Organization) ([]map[string]any, error) { return mapsOf(xs, orgWire) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func createOrg(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "OrganizationCreate")
	if err != nil {
		return nil, err
	}
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		if taken, err := q.SlugTaken(ctx, data.str("slug")); err != nil {
			return nil, err
		} else if taken {
			return nil, problem("slug-taken")
		}
		locale := data.str("locale")
		if locale == "" {
			locale = "en"
		}
		o := db.Organization{ID: newID(), Name: data.str("name"), Slug: data.str("slug"), Locale: locale, CreatedAt: s.storeNow()}
		if err := q.CreateOrg(ctx, db.CreateOrgParams{ID: o.ID, Name: o.Name, Slug: o.Slug, Locale: o.Locale, CreatedAt: o.CreatedAt}); err != nil {
			return nil, err
		}
		if err := q.CreateMembership(ctx, db.CreateMembershipParams{OrgID: o.ID, UserID: r.userID, Role: "owner", Version: 1, CreatedAt: o.CreatedAt}); err != nil {
			return nil, err
		}
		wire := orgWire(o)
		if err := s.audit(ctx, q, r, o.ID, "organization.create", "organization", o.ID, domain.CreationPatch(wire), false); err != nil {
			return nil, err
		}
		m, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: o.ID, UserID: r.userID})
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, o.ID, "membership.create", "membership", r.userID, domain.CreationPatch(memberWire(m)), false); err != nil {
			return nil, err
		}
		return ok(201, wire, "Location", apiBase+"/orgs/"+o.ID), nil
	})
}

func getOrg(s *Server, r *req) (*reply, error) {
	org, _, err := s.member(r.ctx(), s.Store.R, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	return ok(200, orgWire(org)), nil
}

// ---------------------------------------------------------------- members

func memberReply(status int, m db.GetMembershipRow, headers ...string) *reply {
	return ok(status, memberWire(m), append([]string{"ETag", etag(m.OrgID+":"+m.UserID, m.Version)}, headers...)...)
}

func listMembers(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, staffRoles); err != nil {
		return nil, err
	}
	rows, err := q.ListMembers(r.ctx(), me.OrgID)
	if err != nil {
		return nil, err
	}
	p, err := page(s, r, "members:"+me.OrgID, rows, func(xs []db.ListMembersRow) ([]map[string]any, error) {
		return mapsOf(xs, func(m db.ListMembersRow) map[string]any { return memberWire(db.GetMembershipRow(m)) })
	})
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func addMember(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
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
		u, err := q.GetUserByEmail(ctx, strings.ToLower(data.str("email")))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, invalid("/email", "user_unknown") // issue #3: the oracle answers 422
		} else if err != nil {
			return nil, err
		}
		if _, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: me.OrgID, UserID: u.ID}); err == nil {
			return nil, problem("member-exists")
		}
		if err := q.CreateMembership(ctx, db.CreateMembershipParams{OrgID: me.OrgID, UserID: u.ID,
			Role: data.str("role"), Version: 1, CreatedAt: s.storeNow()}); err != nil {
			return nil, err
		}
		m, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: me.OrgID, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "membership.create", "membership", u.ID, domain.CreationPatch(memberWire(m)), false); err != nil {
			return nil, err
		}
		return memberReply(201, m, "Location", apiBase+"/orgs/"+me.OrgID+"/members/"+u.ID), nil
	})
}

func getMember(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	target, err := q.GetMembership(r.ctx(), db.GetMembershipParams{OrgID: me.OrgID, UserID: r.g.Param("userId")})
	if err != nil {
		return nil, notFoundIf(err)
	}
	if me.Role == "member" && target.UserID != me.UserID {
		return nil, errForbidden()
	}
	return memberReply(200, target), nil
}

func updateMember(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		target, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: me.OrgID, UserID: r.g.Param("userId")})
		if err != nil {
			return nil, notFoundIf(err)
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if _, err := r.json(); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "MembershipUpdate")
		if err != nil {
			return nil, err
		}
		if err := ifMatch(r, etag(target.OrgID+":"+target.UserID, target.Version)); err != nil {
			return nil, err
		}
		role := data.str("role")
		if role == target.Role {
			return memberReply(200, target), nil // no-op: same version and ETag, no audit (spec 1.1, #7)
		}
		if target.Role == "owner" && role != "owner" {
			if n, err := q.CountOwners(ctx, me.OrgID); err != nil {
				return nil, err
			} else if n <= 1 {
				return nil, problem("last-owner")
			}
		}
		before := memberWire(target)
		if err := q.SetMemberRole(ctx, db.SetMemberRoleParams{Role: role, OrgID: me.OrgID, UserID: target.UserID}); err != nil {
			return nil, err
		}
		after, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: me.OrgID, UserID: target.UserID})
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "membership.update", "membership", target.UserID, domain.Diff(before, memberWire(after), ""), false); err != nil {
			return nil, err
		}
		return memberReply(200, after), nil
	})
}

func removeMember(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		target, err := q.GetMembership(ctx, db.GetMembershipParams{OrgID: me.OrgID, UserID: r.g.Param("userId")})
		if err != nil {
			return nil, notFoundIf(err)
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if err := ifMatch(r, etag(target.OrgID+":"+target.UserID, target.Version)); err != nil {
			return nil, err
		}
		if target.Role == "owner" {
			if n, err := q.CountOwners(ctx, me.OrgID); err != nil {
				return nil, err
			} else if n <= 1 {
				return nil, problem("last-owner")
			}
		}
		if err := q.DeleteMembership(ctx, db.DeleteMembershipParams{OrgID: me.OrgID, UserID: target.UserID}); err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "membership.delete", "membership", target.UserID, domain.RemovalPatch(), false); err != nil {
			return nil, err
		}
		return ok(204, nil), nil
	})
}

// ---------------------------------------------------------------- venues

func validTimezone(tz string) bool {
	if tz == "UTC" {
		return true
	}
	_, err := time.LoadLocation(tz)
	return err == nil && strings.Contains(tz, "/")
}

func venueReply(status int, v db.Venue, headers ...string) *reply {
	return ok(status, venueWire(v), append([]string{"ETag", etag(v.ID, v.Version)}, headers...)...)
}

func (s *Server) venue(r *req, q *db.Queries, orgID, id string) (db.Venue, error) {
	v, err := q.GetVenue(r.ctx(), id)
	if err != nil {
		return v, notFoundIf(err)
	}
	if v.OrgID != orgID {
		return v, errNotFound()
	}
	return v, nil
}

func listVenues(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	vs, err := q.ListVenues(r.ctx(), me.OrgID)
	if err != nil {
		return nil, err
	}
	p, err := page(s, r, "venues:"+me.OrgID, vs, func(xs []db.Venue) ([]map[string]any, error) { return mapsOf(xs, venueWire) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func createVenue(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "VenueCreate")
		if err != nil {
			return nil, err
		}
		if !validTimezone(data.str("timezone")) {
			return nil, invalid("/timezone", "timezone")
		}
		now := s.storeNow()
		v := db.Venue{ID: newID(), OrgID: me.OrgID, Name: data.str("name"), Address: ns(data.nstr("address")),
			Timezone: data.str("timezone"), Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := q.CreateVenue(ctx, db.CreateVenueParams{ID: v.ID, OrgID: v.OrgID, Name: v.Name, Address: v.Address,
			Timezone: v.Timezone, Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "venue.create", "venue", v.ID, domain.CreationPatch(venueWire(v)), false); err != nil {
			return nil, err
		}
		return venueReply(201, v, "Location", apiBase+"/orgs/"+me.OrgID+"/venues/"+v.ID), nil
	})
}

func getVenue(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	v, err := s.venue(r, q, me.OrgID, r.g.Param("venueId"))
	if err != nil {
		return nil, err
	}
	return venueReply(200, v), nil
}

func updateVenue(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q *db.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		v, err := s.venue(r, q, me.OrgID, r.g.Param("venueId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if _, err := r.json(); err != nil {
			return nil, err
		}
		data, err := s.validated(r, "VenueUpdate")
		if err != nil {
			return nil, err
		}
		if data.has("timezone") && !validTimezone(data.str("timezone")) {
			return nil, invalid("/timezone", "timezone")
		}
		if err := ifMatch(r, etag(v.ID, v.Version)); err != nil {
			return nil, err
		}
		next := v
		if data.has("name") {
			next.Name = data.str("name")
		}
		if data.has("address") {
			next.Address = ns(data.nstr("address"))
		}
		if data.has("timezone") {
			next.Timezone = data.str("timezone")
		}
		if next == v {
			return venueReply(200, v), nil // no-op: same version and ETag, no audit (spec 1.1, #7)
		}
		before := venueWire(v)
		if err := q.UpdateVenue(ctx, db.UpdateVenueParams{Name: next.Name, Address: next.Address, Timezone: next.Timezone,
			UpdatedAt: s.storeNow(), ID: v.ID}); err != nil {
			return nil, err
		}
		after, err := q.GetVenue(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "venue.update", "venue", v.ID, domain.Diff(before, venueWire(after), ""), false); err != nil {
			return nil, err
		}
		return venueReply(200, after), nil
	})
}
