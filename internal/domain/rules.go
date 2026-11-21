// Package domain holds the pure business rules of Aforo (docs/spec.md §2). No I/O, no clock:
// every function receives what it needs, so the rules are tested exhaustively and reused by the
// HTTP layer and the store.
package domain

import "time"

// Booking statuses.
const (
	Confirmed  = "confirmed"
	Waitlisted = "waitlisted"
	Cancelled  = "cancelled"
	CheckedIn  = "checked_in"
)

// Stored event statuses (finished is derived on the wire).
const (
	Draft     = "draft"
	Published = "published"
	Finished  = "finished"
)

// CheckInOpensBefore is how long before the start check-in opens (RN-08).
const CheckInOpensBefore = 30 * time.Minute

// WaitlistCapacity is ceil(capacity × 0.5) seats when the waitlist is enabled, else 0 (RN-03).
func WaitlistCapacity(capacity int64, enabled bool) int64 {
	if !enabled {
		return 0
	}
	return (capacity + 1) / 2
}

// WireStatus derives `finished`: a published event whose end is not after now (spec §1).
func WireStatus(stored string, end, now time.Time) string {
	if stored == Published && !end.After(now) {
		return Finished
	}
	return stored
}

// Bookable is RN-01: only published events that have not started accept bookings.
func Bookable(stored string, start, now time.Time) bool {
	return stored == Published && start.After(now)
}

// Seated reports whether a booking status occupies seats (seatsTaken).
func Seated(status string) bool { return status == Confirmed || status == CheckedIn }

// ActiveForUniqueness is RN-02: statuses that block a second booking (checked_in counts, #2).
func ActiveForUniqueness(status string) bool { return Seated(status) || status == Waitlisted }

// CancelledWithEvent is RN-10: statuses cancelled together with their event.
func CancelledWithEvent(status string) bool { return status == Confirmed || status == Waitlisted }

// Decide is RN-03: confirmed if the seats fit, waitlisted if the waitlist has room, else "".
// The store applies the same decision atomically with conditional UPDATEs (ADR 0001); this pure
// version documents the rule and drives the property tests.
func Decide(capacity int64, waitlistEnabled bool, seatsTaken, waitlistTaken, seats int64) string {
	if seatsTaken+seats <= capacity {
		return Confirmed
	}
	if waitlistEnabled && waitlistTaken+seats <= WaitlistCapacity(capacity, true) {
		return Waitlisted
	}
	return ""
}

// Candidate is one waitlisted booking in FIFO order.
type Candidate struct {
	ID    string
	Seats int64
}

// SelectPromotions is RN-06: scan the FIFO waitlist and promote every booking that fits the
// free seats; one that does not fit is skipped and does not block smaller ones behind it.
func SelectPromotions(free int64, waitlist []Candidate) []string {
	var out []string
	for _, c := range waitlist {
		if free <= 0 {
			break
		}
		if c.Seats <= free {
			out = append(out, c.ID)
			free -= c.Seats
		}
	}
	return out
}

// MemberCancellationOpen is RN-07: a member may cancel while now < start − window.
func MemberCancellationOpen(now, start time.Time, windowMinutes int64) bool {
	return now.Before(start.Add(-time.Duration(windowMinutes) * time.Minute))
}

// CheckInOpen is RN-08: start − 30 min ≤ now ≤ end.
func CheckInOpen(now, start, end time.Time) bool {
	return !now.Before(start.Add(-CheckInOpensBefore)) && !now.After(end)
}
