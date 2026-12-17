package pki

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
)

const day = 24 * time.Hour

// Expiry states shown in lists.
const (
	StatusExpired  = "expired"
	StatusExpiring = "expiring"
	StatusValid    = "valid"
	// StatusNone is an upload without an X.509 certificate.
	StatusNone = "none"
)

// DaysLeft is the number of days until notAfter, counting a started day as a
// whole one: 6 days and 2 hours is 7 days. It is 0 once expired.
func DaysLeft(notAfter, now time.Time) int {
	left := notAfter.Sub(now)
	if left <= 0 {
		return 0
	}
	return int((left + day - 1) / day)
}

// ReminderPoints reads the organization's reminder points, largest first.
// Organizations that set none follow the instance default.
func ReminderPoints(orgSettings json.RawMessage, l identity.InstanceLimits) []int {
	pts := slices.Clone(l.ExpiryRemindersFor(identity.ParseOrgSettings(orgSettings)))
	slices.Sort(pts)
	slices.Reverse(pts)
	return slices.Compact(pts)
}

// reminderPoints reads the reminder points of an organization with the current instance limits.
func reminderPoints(ctx context.Context, q *gen.Queries, orgSettings json.RawMessage) ([]int, error) {
	l, err := identity.LoadInstanceLimits(ctx, q)
	if err != nil {
		return nil, err
	}
	return ReminderPoints(orgSettings, l), nil
}

// Status tells how close a certificate is to expiry. A certificate is
// expiring once its days left reach the earliest (largest) reminder point.
func Status(notAfter *time.Time, now time.Time, points []int) (string, int) {
	if notAfter == nil {
		return StatusNone, 0
	}
	if !now.Before(*notAfter) {
		return StatusExpired, 0
	}
	left := DaysLeft(*notAfter, now)
	if len(points) > 0 && left <= slices.Max(points) {
		return StatusExpiring, left
	}
	return StatusValid, left
}

// DueReminder returns the reminder point to send now, if any. A point is
// reached when the days left are at most the point. Only the most recent
// reached point is sent: points passed while the server was down, or before
// the certificate was uploaded, are skipped rather than sent all at once.
// sent lists the points already sent for this version.
func DueReminder(points []int, notAfter, now time.Time, sent []int) (int, bool) {
	if !now.Before(notAfter) {
		return 0, false
	}
	left := DaysLeft(notAfter, now)
	due := -1
	for _, p := range points {
		if p >= left && (due < 0 || p < due) {
			due = p
		}
	}
	if due < 0 {
		return 0, false
	}
	for _, s := range sent {
		if s <= due {
			return 0, false
		}
	}
	return due, true
}

// Reminder states on the detail page.
const (
	ReminderSent      = "sent"
	ReminderPending   = "pending"
	ReminderSkipped   = "skipped"
	ReminderScheduled = "scheduled"
)

// CertReminder is one reminder point of a certificate version.
type CertReminder struct {
	Days   int        `json:"days"`
	DueAt  time.Time  `json:"due_at" doc:"When the point is reached"`
	State  string     `json:"state" enum:"sent,pending,skipped,scheduled" doc:"sent; pending: reached and about to be sent; skipped: passed without sending because a later point was reached first; scheduled: not reached yet"`
	SentAt *time.Time `json:"sent_at,omitempty"`
	// Deliveries are the results per channel of a sent reminder.
	Deliveries []ReminderDelivery `json:"deliveries"`
}

// ReminderDelivery counts the deliveries of a sent reminder through one channel by state.
type ReminderDelivery struct {
	Channel string `json:"channel" enum:"console,webhook,email"`
	Sent    int    `json:"sent"`
	Pending int    `json:"pending" doc:"Not delivered yet, including failed attempts that will be retried"`
	Failed  int    `json:"failed" doc:"Given up after the last retry"`
}

// ReminderStates lists every reminder point of a version, largest first,
// including points sent before the organization changed its settings.
func ReminderStates(points []int, notAfter, now time.Time, sent map[int]time.Time) []CertReminder {
	all := slices.Clone(points)
	for d := range maps.Keys(sent) {
		if !slices.Contains(all, d) {
			all = append(all, d)
		}
	}
	slices.Sort(all)
	slices.Reverse(all)
	sentDays := slices.Collect(maps.Keys(sent))
	pending, isPending := DueReminder(points, notAfter, now, sentDays)
	out := make([]CertReminder, 0, len(all))
	for _, d := range all {
		r := CertReminder{Days: d, DueAt: notAfter.Add(-time.Duration(d) * day).UTC(), Deliveries: []ReminderDelivery{}}
		switch at, ok := sent[d]; {
		case ok:
			at = at.UTC()
			r.State, r.SentAt = ReminderSent, &at
		case isPending && d == pending:
			r.State = ReminderPending
		case now.Before(r.DueAt):
			r.State = ReminderScheduled
		default:
			r.State = ReminderSkipped
		}
		out = append(out, r)
	}
	return out
}
