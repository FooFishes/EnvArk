// Package session reports when the user leaves the computer: on Windows,
// screen lock, unlock and the end of the session (WTS session
// notifications), so envarkd can wipe and rewrite its secret files.
package session

// Event is a change of the user's session.
type Event int

const (
	// Locked: the screen was locked or the session disconnected.
	Locked Event = iota + 1
	// Unlocked: the user is back.
	Unlocked
	// Ending: the user is logging off or the system shuts down.
	Ending
)

func (e Event) String() string {
	switch e {
	case Locked:
		return "locked"
	case Unlocked:
		return "unlocked"
	case Ending:
		return "ending"
	}
	return "unknown"
}
