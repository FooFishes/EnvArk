// Package notify sends notifications out of EnvArk: email over SMTP and JSON
// webhooks signed with HMAC-SHA256. Features decide what to send and to whom;
// this package only delivers, and tells them when to retry.
package notify

import (
	"time"
)

// RetryDelays are the waits after each failed attempt. A delivery is tried
// once and retried len(RetryDelays) times: after 1 minute, 5 minutes,
// 30 minutes and 2 hours, then it is given up.
var RetryDelays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// MaxAttempts is the number of tries of one delivery.
var MaxAttempts = len(RetryDelays) + 1

// NextAttempt returns when to try again after the given number of failed
// attempts, or false when the delivery should be given up.
func NextAttempt(attempts int, now time.Time) (time.Time, bool) {
	if attempts < 1 || attempts > len(RetryDelays) {
		return time.Time{}, false
	}
	return now.Add(RetryDelays[attempts-1]), true
}
