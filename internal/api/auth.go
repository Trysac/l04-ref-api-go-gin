package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Trysac/l04-ref-api-go-gin/internal/domain"
	"github.com/Trysac/l04-ref-api-go-gin/internal/security"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store"
	"github.com/Trysac/l04-ref-api-go-gin/internal/store/db"
)

const refreshTTL = 14 * 24 * time.Hour

var noStore = []string{"Cache-Control", "no-store"}

// tokenPair issues an access token and a rotated refresh token of family (new family if "").
func (s *Server) tokenPair(ctx context.Context, q store.Queries, u db.User, family string) (map[string]any, error) {
	now := s.now()
	refresh, err := security.RandomToken(32)
	if err != nil {
		return nil, err
	}
	if family == "" {
		family = newID()
	}
	if err := q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
		TokenHash: security.SHA256Hex(refresh), UserID: u.ID, FamilyID: family,
		ExpiresAt: domain.FormatStore(now.Add(refreshTTL)),
	}); err != nil {
		return nil, err
	}
	access, err := s.Issuer.Issue(u.ID, now)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"accessToken": access, "refreshToken": refresh, "tokenType": "Bearer",
		"expiresIn": 900, "user": userWire(u),
	}, nil
}

func register(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "RegisterRequest")
	if err != nil {
		return nil, err
	}
	hash, err := security.HashPassword(data.str("password")) // outside the transaction
	if err != nil {
		return nil, err
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		email := data.str("email")
		if _, err := q.GetUserByEmail(r.ctx(), strings.ToLower(email)); err == nil {
			return nil, problem("email-taken")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		locale := data.str("locale")
		if locale == "" {
			locale = "en"
		}
		u := db.User{ID: newID(), Email: email, EmailLower: strings.ToLower(email),
			DisplayName: data.str("displayName"), Locale: locale, PasswordHash: hash, CreatedAt: s.storeNow()}
		if err := q.CreateUser(r.ctx(), db.CreateUserParams{ID: u.ID, Email: u.Email, EmailLower: u.EmailLower,
			DisplayName: u.DisplayName, Locale: u.Locale, PasswordHash: u.PasswordHash, CreatedAt: u.CreatedAt}); err != nil {
			if uniqueViolation(err) { // a concurrent registration on another replica (ADR 0007)
				return nil, problem("email-taken")
			}
			return nil, err
		}
		pair, err := s.tokenPair(r.ctx(), q, u, "")
		if err != nil {
			return nil, err
		}
		return ok(201, pair, noStore...), nil
	})
}

func login(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "LoginRequest")
	if err != nil {
		return nil, err
	}
	u, lookup := s.Store.R.GetUserByEmail(r.ctx(), strings.ToLower(data.str("email")))
	if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
		return nil, lookup // a database error is a 500, not invalid-credentials (code review C11)
	}
	stored := s.seedHash // equal work for an unknown email
	if lookup == nil {
		stored = u.PasswordHash
	}
	match := security.VerifyPassword(stored, data.str("password")) // outside the transaction
	if lookup != nil || !match {
		return nil, problem("invalid-credentials")
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		if _, err := q.GetUser(r.ctx(), u.ID); err != nil {
			return nil, problem("invalid-credentials")
		}
		pair, err := s.tokenPair(r.ctx(), q, u, "")
		if err != nil {
			return nil, err
		}
		return ok(200, pair, noStore...), nil
	})
}

// refresh rotates the token (spec §3.2). Reusing a rotated token revokes the whole family
// (committed) and answers refresh-reused; anything else invalid is unauthorized.
func refresh(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "RefreshRequest")
	if err != nil {
		return nil, err
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		rec, err := q.GetRefreshToken(r.ctx(), security.SHA256Hex(data.str("refreshToken")))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, problem("unauthorized")
		} else if err != nil {
			return nil, err
		}
		revoked, err := q.FamilyRevoked(r.ctx(), rec.FamilyID)
		if err != nil {
			return nil, err
		}
		u, uerr := q.GetUser(r.ctx(), rec.UserID)
		if revoked || uerr != nil || !domain.ParseStore(rec.ExpiresAt).After(s.now()) {
			return nil, problem("unauthorized")
		}
		if rec.Used == 1 {
			if err := q.RevokeFamily(r.ctx(), rec.FamilyID); err != nil {
				return nil, err
			}
			return nil, &store.Keep{Err: problem("refresh-reused")}
		}
		if err := q.MarkRefreshUsed(r.ctx(), rec.TokenHash); err != nil {
			return nil, err
		}
		pair, err := s.tokenPair(r.ctx(), q, u, rec.FamilyID)
		if err != nil {
			return nil, err
		}
		return ok(200, pair, noStore...), nil
	})
}

func logout(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "RefreshRequest")
	if err != nil {
		return nil, err
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		rec, err := q.GetRefreshToken(r.ctx(), security.SHA256Hex(data.str("refreshToken")))
		if err == nil && rec.UserID == r.userID {
			if err := q.RevokeFamily(r.ctx(), rec.FamilyID); err != nil {
				return nil, err
			}
		}
		return ok(204, nil), nil
	})
}

func getMe(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	u, err := q.GetUser(r.ctx(), r.userID)
	if err != nil {
		return nil, problem("unauthorized")
	}
	ms, err := q.ListUserMemberships(r.ctx(), u.ID)
	if err != nil {
		return nil, err
	}
	list := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		list = append(list, map[string]any{"orgId": m.OrgID, "role": m.Role})
	}
	body := userWire(u)
	body["memberships"] = list
	return ok(200, body, noStore...), nil
}

// ---------------------------------------------------------------- test mode (spec §3.9)

func (s *Server) resetAll(ctx context.Context) error {
	if err := s.Store.Reset(ctx, s.seed, s.seedHash, s.Box.Seal); err != nil {
		return err
	}
	return s.Redis.Clear(ctx)
}

func testReset(s *Server, r *req) (*reply, error) {
	if err := s.resetAll(r.ctx()); err != nil {
		return nil, err
	}
	return ok(204, nil), nil
}

func testFingerprint(s *Server, r *req) (*reply, error) {
	q := s.Store.R
	ctx := r.ctx()
	counts, err := q.Counts(ctx)
	if err != nil {
		return nil, err
	}
	totals, err := q.SeatTotals(ctx)
	if err != nil {
		return nil, err
	}
	events, err := q.AllEvents(ctx)
	if err != nil {
		return nil, err
	}
	byEvent := map[string]int64{}
	for _, e := range events {
		byEvent[s.eventStatus(e)]++
	}
	rows, err := q.BookingCountsByStatus(ctx)
	if err != nil {
		return nil, err
	}
	byBooking := map[string]int64{}
	for _, row := range rows {
		byBooking[row.Status] = row.N
	}
	return ok(200, map[string]any{
		"seedVersion": s.seed.Version,
		"counts": map[string]any{
			"organizations": counts.Organizations, "users": counts.Users, "memberships": counts.Memberships,
			"venues": counts.Venues, "events": counts.Events, "bookings": counts.Bookings,
			"webhookSubscriptions": counts.WebhookSubscriptions,
		},
		"checksums": map[string]any{
			"seatsTaken": totals.SeatsTaken, "waitlistTaken": totals.WaitlistTaken,
			"eventsByStatus": byEvent, "bookingsByStatus": byBooking,
		},
	}), nil
}

func testCreateUsers(s *Server, r *req) (*reply, error) {
	data, err := s.validated(r, "TestUsersRequest")
	if err != nil {
		return nil, err
	}
	return s.tx(r, func(q store.Queries, _ *txState) (*reply, error) {
		orgID := strings.ToLower(data.str("orgId"))
		if _, err := q.GetOrg(r.ctx(), orgID); err != nil {
			return nil, notFoundIf(err)
		}
		role := data.str("role")
		if role == "" {
			role = "member"
		}
		count := data.int("count", 0)
		emails := make([]string, 0, count)
		for n := int64(1); n <= count; n++ {
			email := fmt.Sprintf("%s-%03d@aforo.example", data.str("emailPrefix"), n)
			if _, err := q.GetUserByEmail(r.ctx(), email); err == nil {
				return nil, problem("email-taken")
			}
			emails = append(emails, email)
		}
		now := s.now()
		out := make([]map[string]any, 0, len(emails))
		for _, email := range emails {
			id := newID()
			if err := q.CreateUser(r.ctx(), db.CreateUserParams{ID: id, Email: email, EmailLower: email,
				DisplayName: strings.SplitN(email, "@", 2)[0], Locale: "en", PasswordHash: s.seedHash,
				CreatedAt: s.storeNow()}); err != nil {
				if uniqueViolation(err) {
					return nil, problem("email-taken")
				}
				return nil, err
			}
			if err := q.CreateMembership(r.ctx(), db.CreateMembershipParams{OrgID: orgID, UserID: id, Role: role,
				Version: 1, CreatedAt: s.storeNow()}); err != nil {
				return nil, err
			}
			token, err := s.Issuer.Issue(id, now)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]any{"id": id, "email": email, "accessToken": token})
		}
		return ok(201, map[string]any{"users": out}), nil
	})
}
