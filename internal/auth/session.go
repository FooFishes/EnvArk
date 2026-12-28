package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"
)

// CookieName is the session cookie set on login.
const CookieName = "envark_session"

// ErrNoSession means the token is unknown, expired or revoked.
var ErrNoSession = errors.New("auth: no session")

// Session is a browser login.
type Session struct {
	ID         string    `json:"-"`
	UserID     uuid.UUID `json:"uid"`
	CreatedAt  time.Time `json:"created"`
	LastSeenAt time.Time `json:"seen"`
	// VerifiedAt is when the user last proved their identity (login or reauth).
	VerifiedAt time.Time `json:"verified"`
	// MFAPending is set after the password step while a second factor is due.
	MFAPending bool `json:"mfa_pending,omitempty"`
	// ByEmail: the login came through a mailed link, which also serves whoever
	// forgot the password.
	ByEmail bool `json:"by_email,omitempty"`
}

// Sessions stores sessions in Redis.
type Sessions struct {
	rdb    *redis.Client
	idle   time.Duration
	maxAge time.Duration
	now    func() time.Time
}

// NewSessions returns a session store with the given idle timeout and absolute lifetime.
func NewSessions(rdb *redis.Client, idle, maxAge time.Duration) *Sessions {
	return &Sessions{rdb: rdb, idle: idle, maxAge: maxAge, now: time.Now}
}

// Idle returns the inactivity timeout.
func (s *Sessions) Idle() time.Duration { return s.idle }

func sessionKey(id string) string          { return "envark:session:" + id }
func userSessionsKey(uid uuid.UUID) string { return "envark:user-sessions:" + uid.String() }
func mfaPendingTTL() time.Duration         { return 5 * time.Minute }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Create starts a session and returns the token for the cookie.
func (s *Sessions) Create(ctx context.Context, uid uuid.UUID, mfaPending bool) (string, *Session, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	sess := &Session{ID: hashToken(token), UserID: uid, CreatedAt: now, LastSeenAt: now, VerifiedAt: now, MFAPending: mfaPending}
	if err := s.save(ctx, sess); err != nil {
		return "", nil, err
	}
	if err := s.rdb.SAdd(ctx, userSessionsKey(uid), sess.ID).Err(); err != nil {
		return "", nil, err
	}
	s.rdb.Expire(ctx, userSessionsKey(uid), s.maxAge)
	return token, sess, nil
}

func (s *Sessions) ttl(sess *Session) time.Duration {
	if sess.MFAPending {
		return mfaPendingTTL()
	}
	remaining := s.maxAge - s.now().Sub(sess.CreatedAt)
	return min(s.idle, remaining)
}

func (s *Sessions) save(ctx context.Context, sess *Session) error {
	b, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	ttl := s.ttl(sess)
	if ttl <= 0 {
		return ErrNoSession
	}
	return s.rdb.Set(ctx, sessionKey(sess.ID), b, ttl).Err()
}

// Lookup returns the session for a cookie token and records activity.
func (s *Sessions) Lookup(ctx context.Context, token string) (*Session, error) {
	return s.lookup(ctx, token, true)
}

// LookupIdle returns the session for a cookie token without recording
// activity: the request was sent while the user was away, such as a poll.
func (s *Sessions) LookupIdle(ctx context.Context, token string) (*Session, error) {
	return s.lookup(ctx, token, false)
}

func (s *Sessions) lookup(ctx context.Context, token string, active bool) (*Session, error) {
	if token == "" {
		return nil, ErrNoSession
	}
	id := hashToken(token)
	b, err := s.rdb.Get(ctx, sessionKey(id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	var sess Session
	if err := json.Unmarshal(b, &sess); err != nil {
		return nil, ErrNoSession
	}
	sess.ID = id
	now := s.now()
	if now.Sub(sess.CreatedAt) >= s.maxAge {
		_ = s.Delete(ctx, &sess)
		return nil, ErrNoSession
	}
	// Refresh the idle timer at most once a minute.
	if active && !sess.MFAPending && now.Sub(sess.LastSeenAt) > time.Minute {
		sess.LastSeenAt = now
		if err := s.save(ctx, &sess); err != nil && !errors.Is(err, ErrNoSession) {
			return nil, err
		}
	}
	return &sess, nil
}

// Update writes a modified session back.
func (s *Sessions) Update(ctx context.Context, sess *Session) error { return s.save(ctx, sess) }

// Delete ends one session.
func (s *Sessions) Delete(ctx context.Context, sess *Session) error {
	s.rdb.SRem(ctx, userSessionsKey(sess.UserID), sess.ID)
	return s.rdb.Del(ctx, sessionKey(sess.ID)).Err()
}

// DeleteAllForUser ends every session of a user except keep (which may be
// empty), for example after a password change or when the user is disabled.
func (s *Sessions) DeleteAllForUser(ctx context.Context, uid uuid.UUID, keep string) error {
	ids, err := s.rdb.SMembers(ctx, userSessionsKey(uid)).Result()
	if err != nil {
		return err
	}
	var keys []string
	for _, id := range ids {
		if id == keep {
			continue
		}
		keys = append(keys, sessionKey(id))
		s.rdb.SRem(ctx, userSessionsKey(uid), id)
	}
	if len(keys) == 0 {
		return nil
	}
	return s.rdb.Del(ctx, keys...).Err()
}
