package api

import (
	"database/sql"
	"encoding/json"
	"math"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

// ---------------------------------------------------------------- calendar (RN-13)

type calendarClaims struct {
	O string `json:"o"`
	T string `json:"t"`
}

func createCalendarToken(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		id := newID()
		now := s.storeNow()
		if err := q.InsertCalendarToken(ctx, db.InsertCalendarTokenParams{ID: id, OrgID: me.OrgID, CreatedAt: now}); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(calendarClaims{O: me.OrgID, T: id})
		token := s.signer.Sign(raw)
		rep := map[string]any{"id": id, "orgId": me.OrgID, "createdAt": wireTS(now)}
		if err := s.audit(ctx, q, r, me.OrgID, "calendar_token.create", "calendar_token", id, domain.CreationPatch(rep), false); err != nil {
			return nil, err
		}
		return ok(201, map[string]any{
			"id": id, "token": token, "url": apiBase + "/orgs/" + me.OrgID + "/calendar.ics?token=" + token,
			"createdAt": wireTS(now),
		}, noStore...), nil
	})
}

func revokeCalendarToken(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		rec, err := q.GetCalendarToken(ctx, r.g.Param("tokenId"))
		if err != nil || rec.OrgID != me.OrgID {
			return nil, errNotFound() // looked up before the role check
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if rec.Revoked == 0 { // revoking twice is 204 with no second audit entry (spec 1.1, #16)
			if err := q.RevokeCalendarToken(ctx, rec.ID); err != nil {
				return nil, err
			}
			patch := []map[string]any{{"op": "add", "path": "/revoked", "value": true}}
			if err := s.audit(ctx, q, r, me.OrgID, "calendar_token.revoke", "calendar_token", rec.ID, patch, false); err != nil {
				return nil, err
			}
		}
		return ok(204, nil), nil
	})
}

// calendarFeed is public: any invalid, tampered, foreign or revoked token is 404.
func calendarFeed(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	ctx := r.ctx()
	orgID := r.g.Param("orgId")
	org, err := q.GetOrg(ctx, orgID)
	if err != nil {
		return nil, notFoundIf(err)
	}
	var c calendarClaims
	payload := s.signer.Verify(r.query["token"])
	if payload == nil || json.Unmarshal(payload, &c) != nil || c.O != orgID {
		return nil, errNotFound()
	}
	rec, err := q.GetCalendarToken(ctx, c.T)
	if err != nil {
		return nil, notFoundIf(err)
	}
	if rec.Revoked == 1 || rec.OrgID != orgID {
		return nil, errNotFound()
	}
	events, err := q.ListPublishedEvents(ctx, orgID)
	if err != nil {
		return nil, err
	}
	feed := make([]domain.FeedEvent, 0, len(events))
	venues := map[string]db.Venue{}
	for _, e := range events {
		v, cached := venues[e.VenueID]
		if !cached {
			if v, err = q.GetVenue(ctx, e.VenueID); err != nil {
				return nil, err
			}
			venues[e.VenueID] = v
		}
		var desc *string
		if e.Description.Valid {
			desc = &e.Description.String
		}
		feed = append(feed, domain.FeedEvent{ID: e.ID, Title: e.Title, Description: desc,
			Start: domain.ParseStore(e.StartAt), End: domain.ParseStore(e.EndAt),
			VenueName: v.Name, UpdatedAt: domain.ParseStore(e.UpdatedAt)})
	}
	return &reply{status: 200, raw: []byte(domain.RenderCalendar(org.Name, feed, s.now())),
		media: "text/calendar; charset=utf-8", headers: map[string]string{"Cache-Control": "no-store"}}, nil
}

// ---------------------------------------------------------------- webhooks (spec §3.6)

func (s *Server) webhook(r *req, q store.Queries, orgID, id string) (db.WebhookSubscription, error) {
	w, err := q.GetWebhook(r.ctx(), id)
	if err != nil {
		return w, notFoundIf(err)
	}
	if w.OrgID != orgID {
		return w, errNotFound()
	}
	return w, nil
}

// URLAllowed is the SSRF guard (create and every attempt): test mode allows loopback; otherwise
// only https URLs whose every resolved address is globally routable.
func (s *Server) URLAllowed(r *req, url string) bool {
	return s.Settings.TestMode || security.PublicHTTPS(r.ctx(), url, s.Resolve)
}

func listWebhooks(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	ws, err := q.ListWebhooks(r.ctx(), me.OrgID)
	if err != nil {
		return nil, err
	}
	p, err := page(s, r, "webhooks:"+me.OrgID, ws, func(xs []db.WebhookSubscription) ([]map[string]any, error) {
		return mapsOf(xs, webhookWire)
	})
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

func createWebhook(s *Server, r *req) (*reply, error) {
	// 404 → 403 → 422 and the SSRF guard's DNS lookup run before the write transaction, so a
	// slow resolver never holds the single writer (security review S1, code review C4).
	_, me, err := s.member(r.ctx(), s.Store.R, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	data, err := s.validated(r, "WebhookSubscriptionCreate")
	if err != nil {
		return nil, err
	}
	if !s.URLAllowed(r, data.str("url")) {
		return nil, invalid("/url", "url_private")
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		secret := "whsec_" + security.RandomHex(32)
		sealed, err := s.Box.Seal(secret)
		if err != nil {
			return nil, err
		}
		events, _ := json.Marshal(data.strings("events"))
		w := db.WebhookSubscription{ID: newID(), OrgID: me.OrgID, Url: data.str("url"), Events: string(events),
			Description: ns(data.nstr("description")), SealedSecret: sealed, Active: 1, Version: 1, CreatedAt: s.storeNow()}
		if err := q.CreateWebhook(ctx, db.CreateWebhookParams{ID: w.ID, OrgID: w.OrgID, Url: w.Url, Events: w.Events,
			Description: w.Description, SealedSecret: sealed, Active: 1, Version: 1, CreatedAt: w.CreatedAt}); err != nil {
			return nil, err
		}
		wire := webhookWire(w)
		if err := s.audit(ctx, q, r, me.OrgID, "webhook.create", "webhook", w.ID, domain.CreationPatch(wire), false); err != nil {
			return nil, err
		}
		body := map[string]any{"secret": secret}
		for k, v := range wire {
			body[k] = v
		}
		return ok(201, body, "ETag", etag(w.ID, w.Version), "Location", apiBase+"/orgs/"+me.OrgID+"/webhooks/"+w.ID,
			"Cache-Control", "no-store"), nil
	})
}

func getWebhook(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	w, err := s.webhook(r, q, me.OrgID, r.g.Param("webhookId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	return ok(200, webhookWire(w), "ETag", etag(w.ID, w.Version)), nil
}

func deleteWebhook(s *Server, r *req) (*reply, error) {
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		w, err := s.webhook(r, q, me.OrgID, r.g.Param("webhookId"))
		if err != nil {
			return nil, err
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if err := ifMatch(r, etag(w.ID, w.Version)); err != nil {
			return nil, err
		}
		if err := q.DeleteWebhookDeliveries(ctx, w.ID); err != nil {
			return nil, err
		}
		if err := q.DeleteWebhook(ctx, w.ID); err != nil {
			return nil, err
		}
		if err := s.audit(ctx, q, r, me.OrgID, "webhook.delete", "webhook", w.ID, domain.RemovalPatch(), false); err != nil {
			return nil, err
		}
		return ok(204, nil), nil
	})
}

func listDeliveries(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	w, err := s.webhook(r, q, me.OrgID, r.g.Param("webhookId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	p, err := keyPage(s, r, "deliveries:"+w.ID, pageKey{Q: math.MaxInt64},
		func(before pageKey, n int64) ([]db.WebhookDelivery, error) {
			return q.ListDeliveriesPage(r.ctx(), db.ListDeliveriesPageParams{WebhookID: w.ID, BeforeSeq: before.Q, MaxRows: n})
		},
		func(d db.WebhookDelivery) pageKey { return pageKey{Q: d.Seq} },
		func(xs []db.WebhookDelivery) ([]map[string]any, error) { return mapsOf(xs, deliveryWire) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}

// redeliver schedules one immediate attempt of the same delivery (spec §3.6): 202.
func redeliver(s *Server, r *req) (*reply, error) {
	rep, err := s.tx(r, func(q store.Queries, st *txState) (*reply, error) {
		ctx := r.ctx()
		_, me, err := s.member(ctx, q, r, r.g.Param("orgId"))
		if err != nil {
			return nil, err
		}
		w, err := s.webhook(r, q, me.OrgID, r.g.Param("webhookId"))
		if err != nil {
			return nil, err
		}
		d, err := q.GetDelivery(ctx, r.g.Param("deliveryId"))
		if err != nil || d.WebhookID != w.ID {
			return nil, errNotFound()
		}
		if err := requireRole(me, ownerRole); err != nil {
			return nil, err
		}
		if d.LeaseUntilUnixMs > realNow().UnixMilli() {
			// An attempt is running: the dispatcher schedules one more right after it.
			if err := q.RequestRedeliver(ctx, d.ID); err != nil {
				return nil, err
			}
		} else if err := q.Redeliver(ctx, db.RedeliverParams{
			NextAttemptAt: sql.NullString{String: s.storeNow(), Valid: true}, DueUnixMs: realNow().UnixMilli(), ID: d.ID,
		}); err != nil {
			return nil, err
		}
		st.emitted = true
		if d, err = q.GetDelivery(ctx, d.ID); err != nil {
			return nil, err
		}
		return ok(202, deliveryWire(d)), nil
	})
	return rep, err
}

// ---------------------------------------------------------------- audit (RN-12)

var auditTypes = []string{"organization", "membership", "invitation", "venue", "event", "booking", "webhook", "calendar_token"}

func listAudit(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	_, me, err := s.member(r.ctx(), q, r, r.g.Param("orgId"))
	if err != nil {
		return nil, err
	}
	if err := requireRole(me, ownerRole); err != nil {
		return nil, err
	}
	rtype, hasType, err := enumParam(r, "resourceType", auditTypes...)
	if err != nil {
		return nil, err
	}
	rid, hasID, err := uuidParam(r, "resourceId")
	if err != nil {
		return nil, err
	}
	p, err := keyPage(s, r, "audit:"+me.OrgID, pageKey{Q: math.MaxInt64},
		func(before pageKey, n int64) ([]db.AuditEntry, error) {
			return q.ListAuditPage(r.ctx(), db.ListAuditPageParams{
				OrgID:        me.OrgID,
				ResourceType: sql.NullString{String: rtype, Valid: hasType},
				ResourceID:   sql.NullString{String: rid, Valid: hasID},
				BeforeSeq:    before.Q, MaxRows: n,
			})
		},
		func(a db.AuditEntry) pageKey { return pageKey{Q: a.Seq} },
		func(xs []db.AuditEntry) ([]map[string]any, error) { return mapsOf(xs, auditWire) })
	if err != nil {
		return nil, err
	}
	return ok(200, p), nil
}
