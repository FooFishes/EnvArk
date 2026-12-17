package pki

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/FooFishes/EnvArk/internal/identity"
)

var now = time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

func in(d time.Duration) time.Time { return now.Add(d) }

func TestDaysLeft(t *testing.T) {
	cases := []struct {
		notAfter time.Time
		want     int
	}{
		{in(7 * day), 7},
		{in(6*day + 22*time.Hour), 7},
		{in(7*day + time.Minute), 8},
		{in(time.Minute), 1},
		{now, 0},
		{in(-day), 0},
	}
	for _, c := range cases {
		if got := DaysLeft(c.notAfter, now); got != c.want {
			t.Errorf("DaysLeft(%v) = %d, want %d", c.notAfter.Sub(now), got, c.want)
		}
	}
}

func TestStatus(t *testing.T) {
	pts := []int{30, 14, 7, 1}
	at := func(d time.Duration) *time.Time { v := in(d); return &v }
	cases := []struct {
		notAfter *time.Time
		status   string
		days     int
	}{
		{nil, StatusNone, 0},
		{at(-time.Hour), StatusExpired, 0},
		{at(7 * day), StatusExpiring, 7},
		{at(30 * day), StatusExpiring, 30},
		{at(30*day + time.Hour), StatusValid, 31},
		{at(93 * day), StatusValid, 93},
	}
	for _, c := range cases {
		s, d := Status(c.notAfter, now, pts)
		if s != c.status || d != c.days {
			t.Errorf("Status(%v) = %s %d, want %s %d", c.notAfter, s, d, c.status, c.days)
		}
	}
}

func TestReminderPoints(t *testing.T) {
	if got := ReminderPoints(json.RawMessage(`{}`), identity.InstanceLimits{}); !slices.Equal(got, []int{30, 14, 7, 1}) {
		t.Fatalf("default %v", got)
	}
	if got := ReminderPoints(json.RawMessage(`{"expiry_reminders":[3,60,3,10]}`), identity.InstanceLimits{ExpiryReminders: []int{5}}); !slices.Equal(got, []int{60, 10, 3}) {
		t.Fatalf("custom %v", got)
	}
	if got := ReminderPoints(json.RawMessage(`{}`), identity.InstanceLimits{ExpiryReminders: []int{5, 20}}); !slices.Equal(got, []int{20, 5}) {
		t.Fatalf("instance default %v", got)
	}
}

func TestDueReminder(t *testing.T) {
	pts := []int{30, 14, 7, 1}
	cases := []struct {
		name     string
		notAfter time.Time
		sent     []int
		want     int
		ok       bool
	}{
		{"far away", in(40 * day), nil, 0, false},
		{"first point reached", in(30 * day), nil, 30, true},
		{"first point already sent", in(29 * day), []int{30}, 0, false},
		{"next point reached", in(14 * day), []int{30}, 14, true},
		{"started day counts", in(13*day + 23*time.Hour), []int{30}, 14, true},
		{"uploaded late sends only the latest point", in(5 * day), nil, 7, true},
		{"down for a while catches up once", in(day / 2), []int{30, 14}, 1, true},
		{"last point sent", in(day / 2), []int{30, 14, 7, 1}, 0, false},
		{"expired", in(-time.Minute), nil, 0, false},
	}
	for _, c := range cases {
		got, ok := DueReminder(pts, c.notAfter, now, c.sent)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %d %v, want %d %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// Walking day by day through a certificate's life sends each point once.
func TestDueReminderOncePerPoint(t *testing.T) {
	pts := []int{30, 14, 7, 1}
	notAfter := in(45 * day)
	var sent []int
	for h := 0; h < 46*24; h++ {
		at := now.Add(time.Duration(h) * time.Hour)
		if d, ok := DueReminder(pts, notAfter, at, sent); ok {
			sent = append(sent, d)
		}
	}
	if !slices.Equal(sent, []int{30, 14, 7, 1}) {
		t.Fatalf("sent %v", sent)
	}
}

func TestReminderStates(t *testing.T) {
	pts := []int{30, 14, 7, 1}
	notAfter := in(7 * day)
	sent := map[int]time.Time{30: in(-23 * day), 60: in(-53 * day)}
	got := ReminderStates(pts, notAfter, now, sent)
	want := []struct {
		days  int
		state string
	}{{60, ReminderSent}, {30, ReminderSent}, {14, ReminderSkipped}, {7, ReminderPending}, {1, ReminderScheduled}}
	if len(got) != len(want) {
		t.Fatalf("got %d states", len(got))
	}
	for i, w := range want {
		if got[i].Days != w.days || got[i].State != w.state {
			t.Errorf("state %d: got %d %s, want %d %s", i, got[i].Days, got[i].State, w.days, w.state)
		}
	}
	if !got[4].DueAt.Equal(in(6 * day)) {
		t.Errorf("due at %v", got[4].DueAt)
	}
}
