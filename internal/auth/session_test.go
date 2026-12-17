package auth

import (
	"context"
	"os"
	"testing"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"
)

func TestIdleRequestsDoNotKeepTheSessionAlive(t *testing.T) {
	url := os.Getenv("ENVARK_TEST_REDIS_URL")
	if url == "" {
		t.Skip("ENVARK_TEST_REDIS_URL not set")
	}
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(opt)
	t.Cleanup(func() { rdb.Close() })
	ctx := context.Background()
	now := time.Now()
	s := NewSessions(rdb, 30*time.Minute, 24*time.Hour)
	s.now = func() time.Time { return now }
	token, _, err := s.Create(ctx, uuid.NewV7(), false)
	if err != nil {
		t.Fatal(err)
	}
	seen := func() time.Time {
		sess, err := s.LookupIdle(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return sess.LastSeenAt
	}
	start := seen()
	now = now.Add(10 * time.Minute)
	if got := seen(); !got.Equal(start) {
		t.Fatalf("an idle request moved the activity to %v", got)
	}
	if _, err := s.Lookup(ctx, token); err != nil {
		t.Fatal(err)
	}
	if got := seen(); !got.Equal(now) {
		t.Fatalf("an active request left the activity at %v", got)
	}
}
