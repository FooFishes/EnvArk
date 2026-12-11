package changefeed

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/redis/go-redis/v9"
)

// source is where a replica reads events from.
type source interface {
	// Run delivers live events to onEvent and calls onSubscribed whenever the
	// subscription starts or restarts after a lost connection. It returns
	// when ctx ends.
	Run(ctx context.Context, onEvent func(event), onSubscribed func())
	// After returns up to count kept events with ids after id, oldest first.
	After(ctx context.Context, id string, count int64) ([]event, error)
	// Oldest and Newest return the ids at both ends of what is kept, or "".
	Oldest(ctx context.Context) (string, error)
	Newest(ctx context.Context) (string, error)
}

// subBuffer is how many events a slow client may fall behind before its
// stream ends; it then reconnects and resumes from the stream.
const subBuffer = 256

// subscriber is one client stream on this replica.
type subscriber struct {
	org uuid.UUID
	ch  chan event
	// lost is closed when the buffer overflowed and events were dropped.
	lost     chan struct{}
	overflow bool
}

// offer queues ev without blocking the hub. Called with hub.mu held.
func (s *subscriber) offer(ev event) {
	if s.overflow {
		return
	}
	select {
	case s.ch <- ev:
	default:
		s.overflow = true
		close(s.lost)
	}
}

// hub fans the events of one subscription out to this replica's clients.
type hub struct {
	src  source
	log  *slog.Logger
	once sync.Once

	mu   sync.Mutex
	subs map[*subscriber]struct{}
	// last is the id of the newest event dispatched, "" before the first
	// subscription.
	last string
}

func newHub(src source, log *slog.Logger) *hub {
	return &hub{src: src, log: log, subs: map[*subscriber]struct{}{}}
}

// subscribe starts the replica's subscription on first use and registers a
// client of org.
func (h *hub) subscribe(org uuid.UUID) *subscriber {
	h.once.Do(func() { go h.src.Run(context.Background(), h.dispatch, h.subscribed) })
	s := &subscriber{org: org, ch: make(chan event, subBuffer), lost: make(chan struct{})}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *hub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// subscribed runs when the subscription (re)starts. The first time it notes
// where the stream ends; afterwards it dispatches what was published while
// the connection was down.
func (h *hub) subscribed() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h.mu.Lock()
	last := h.last
	h.mu.Unlock()
	if last == "" {
		newest, err := h.src.Newest(ctx)
		if err != nil {
			h.log.Warn("read change stream", "err", err)
		}
		if newest == "" {
			newest = "0-0"
		}
		h.mu.Lock()
		if h.last == "" {
			h.last = newest
		}
		h.mu.Unlock()
		return
	}
	for {
		evs, err := h.src.After(ctx, last, 500)
		if err != nil {
			h.log.Warn("catch up on change stream", "err", err)
			return
		}
		for _, ev := range evs {
			h.dispatch(ev)
			last = ev.ID
		}
		if len(evs) < 500 {
			return
		}
	}
}

// dispatch hands ev to the clients of its organization, once and in order.
func (h *hub) dispatch(ev event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last != "" && compareIDs(ev.ID, h.last) <= 0 {
		return
	}
	h.last = ev.ID
	for s := range h.subs {
		if s.org == ev.Org {
			s.offer(ev)
		}
	}
}

// redisSource reads events from Redis.
type redisSource struct{ rdb *redis.Client }

func (r *redisSource) Run(ctx context.Context, onEvent func(event), onSubscribed func()) {
	ps := r.rdb.Subscribe(ctx, channelName)
	defer ps.Close()
	for msg := range ps.ChannelWithSubscriptions(redis.WithChannelSize(1024)) {
		switch m := msg.(type) {
		case *redis.Subscription:
			if m.Kind == "subscribe" {
				onSubscribed()
			}
		case *redis.Message:
			id, payload, ok := strings.Cut(m.Payload, " ")
			if !ok {
				continue
			}
			var rec record
			if json.Unmarshal([]byte(payload), &rec) == nil {
				onEvent(event{ID: id, record: rec})
			}
		}
	}
}

func decodeEntries(msgs []redis.XMessage) []event {
	out := make([]event, 0, len(msgs))
	for _, m := range msgs {
		raw, _ := m.Values["r"].(string)
		var rec record
		if json.Unmarshal([]byte(raw), &rec) == nil {
			out = append(out, event{ID: m.ID, record: rec})
		}
	}
	return out
}

func (r *redisSource) After(ctx context.Context, id string, count int64) ([]event, error) {
	msgs, err := r.rdb.XRangeN(ctx, streamKey, "("+id, "+", count).Result()
	if err != nil {
		return nil, err
	}
	return decodeEntries(msgs), nil
}

func (r *redisSource) Oldest(ctx context.Context) (string, error) {
	msgs, err := r.rdb.XRangeN(ctx, streamKey, "-", "+", 1).Result()
	return firstID(msgs, err)
}

func (r *redisSource) Newest(ctx context.Context) (string, error) {
	msgs, err := r.rdb.XRevRangeN(ctx, streamKey, "+", "-", 1).Result()
	return firstID(msgs, err)
}

func firstID(msgs []redis.XMessage, err error) (string, error) {
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil || len(msgs) == 0 {
		return "", err
	}
	return msgs[0].ID, nil
}
