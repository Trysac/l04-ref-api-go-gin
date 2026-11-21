package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// operations is the route table: one row per contract operation (contract/openapi.yaml).
func (s *Server) operations() []route {
	const org = "/api/v1/orgs/:orgId"
	public := func(m, p string, h handler, ip string) route { return route{method: m, path: p, h: h, ipLimit: ip} }
	authed := func(m, p string, h handler) route { return route{method: m, path: p, h: h, auth: true} }
	// limited adds a per-user policy evaluated right after `user` (spec 2.0 §3.5, `invite`).
	limited := func(m, p string, h handler, policy string) route {
		return route{method: m, path: p, h: h, auth: true, userLimit: policy}
	}
	test := func(m, p string, h handler) route { return route{method: m, path: p, h: h, testOnly: true} }
	return []route{
		public(http.MethodPost, "/api/v1/auth/register", register, "register"),
		public(http.MethodPost, "/api/v1/auth/login", login, "login"),
		public(http.MethodPost, "/api/v1/auth/refresh", refresh, "refresh"),
		authed(http.MethodPost, "/api/v1/auth/logout", logout),
		authed(http.MethodGet, "/api/v1/me", getMe),
		authed(http.MethodGet, "/api/v1/me/invitations", listMyInvitations),
		authed(http.MethodPost, "/api/v1/me/invitations/:invitationId/accept", acceptInvitation),
		authed(http.MethodGet, "/api/v1/orgs", listOrgs),
		authed(http.MethodPost, "/api/v1/orgs", createOrg),
		authed(http.MethodGet, org, getOrg),
		authed(http.MethodGet, org+"/members", listMembers),
		limited(http.MethodPost, org+"/members", addMember, "invite"),
		authed(http.MethodGet, org+"/members/:userId", getMember),
		authed(http.MethodPatch, org+"/members/:userId", updateMember),
		authed(http.MethodDelete, org+"/members/:userId", removeMember),
		authed(http.MethodGet, org+"/invitations", listInvitations),
		authed(http.MethodDelete, org+"/invitations/:invitationId", revokeInvitation),
		authed(http.MethodGet, org+"/venues", listVenues),
		authed(http.MethodPost, org+"/venues", createVenue),
		authed(http.MethodGet, org+"/venues/:venueId", getVenue),
		authed(http.MethodPatch, org+"/venues/:venueId", updateVenue),
		authed(http.MethodGet, org+"/events", listEvents),
		authed(http.MethodPost, org+"/events", createEvent),
		authed(http.MethodGet, org+"/events/:eventId", getEvent),
		authed(http.MethodPatch, org+"/events/:eventId", updateEvent),
		authed(http.MethodPost, org+"/events/:eventId/publish", publishEvent),
		authed(http.MethodPost, org+"/events/:eventId/cancel", cancelEvent),
		authed(http.MethodGet, org+"/events/:eventId/availability", getAvailability),
		authed(http.MethodGet, org+"/events/:eventId/bookings", listEventBookings),
		authed(http.MethodPost, org+"/events/:eventId/bookings", createBooking),
		authed(http.MethodGet, org+"/events/:eventId/bookings.csv", exportCSV),
		authed(http.MethodGet, org+"/bookings/:bookingId", getBooking),
		authed(http.MethodPost, org+"/bookings/:bookingId/cancel", cancelBooking),
		authed(http.MethodPost, org+"/bookings/:bookingId/check-in", checkIn),
		authed(http.MethodGet, org+"/me/bookings", listMyBookings),
		authed(http.MethodPost, org+"/calendar-tokens", createCalendarToken),
		authed(http.MethodDelete, org+"/calendar-tokens/:tokenId", revokeCalendarToken),
		public(http.MethodGet, org+"/calendar.ics", calendarFeed, ""),
		authed(http.MethodGet, org+"/webhooks", listWebhooks),
		authed(http.MethodPost, org+"/webhooks", createWebhook),
		authed(http.MethodGet, org+"/webhooks/:webhookId", getWebhook),
		authed(http.MethodDelete, org+"/webhooks/:webhookId", deleteWebhook),
		authed(http.MethodGet, org+"/webhooks/:webhookId/deliveries", listDeliveries),
		authed(http.MethodPost, org+"/webhooks/:webhookId/deliveries/:deliveryId/redeliver", redeliver),
		authed(http.MethodGet, org+"/audit", listAudit),
		test(http.MethodPost, "/__test__/reset", testReset),
		test(http.MethodGet, "/__test__/fingerprint", testFingerprint),
		test(http.MethodPost, "/__test__/users", testCreateUsers),
	}
}

type operational struct {
	path string
	h    gin.HandlerFunc
}

func (s *Server) operational() []operational {
	return []operational{
		{"/healthz", func(g *gin.Context) { g.JSON(200, gin.H{"status": "ok"}) }},
		{"/readyz", s.readyz},
		{"/metrics", s.metrics.handler()},
		{"/openapi.json", func(g *gin.Context) { g.Data(200, "application/json", s.openapi) }},
		{"/.well-known/jwks.json", func(g *gin.Context) { g.JSON(200, s.Issuer.JWKS()) }},
	}
}

// readyz aggregates the database, Redis and the outbox worker with short timeouts; it also
// reports the build version and the applied migration (L01 review F9).
func (s *Server) readyz(g *gin.Context) {
	ctx, cancel := context.WithTimeout(g.Request.Context(), 2*time.Second)
	defer cancel()
	checks := gin.H{"version": Version}
	if s.draining.Load() {
		g.JSON(503, gin.H{"status": "down", "checks": gin.H{"shutdown": "draining"}})
		return
	}
	healthy, degraded := true, false
	if err := s.Store.Ping(ctx); err != nil {
		checks["store"], healthy = "down", false
	} else if v, err := s.Store.MigrationVersion(ctx); err != nil {
		checks["store"], healthy = "down", false
	} else {
		checks["store"] = "ok"
		checks["migration"] = strconv.FormatInt(v, 10)
	}
	if err := s.Redis.Ping(ctx); err != nil {
		// Redis only holds what can be lost (ADR 0003): rate limits fail open, so the instance
		// stays in rotation, degraded (review A6).
		checks["redis"], degraded = "down", true
	} else if s.Redis.Embedded {
		checks["redis"] = "ok (embedded)"
	} else {
		checks["redis"] = "ok"
	}
	if s.DispatcherAlive == nil || s.DispatcherAlive() {
		checks["outbox"] = "ok"
	} else {
		checks["outbox"], healthy = "down", false
	}
	if healthy {
		status := "ok"
		if degraded {
			status = "degraded"
		}
		g.JSON(200, gin.H{"status": status, "checks": checks})
		return
	}
	g.JSON(503, gin.H{"status": "down", "checks": checks})
}
