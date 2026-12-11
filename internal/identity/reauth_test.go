package identity

import "testing"

// Reauth and login share one limit: the tenth failure locks the account.
func TestLockedAt(t *testing.T) {
	for n, want := range map[int64]bool{0: false, 1: false, maxLoginFailures - 1: false, maxLoginFailures: true, maxLoginFailures + 3: true} {
		if got := lockedAt(n); got != want {
			t.Errorf("lockedAt(%d) = %v, want %v", n, got, want)
		}
	}
}
