package changefeed

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// Stream timing.
const (
	// heartbeat keeps proxies from closing an idle stream.
	heartbeat = 20 * time.Second
	// maxStreamAge ends every stream after a while; the client reconnects with
	// Last-Event-ID, which checks its credentials and path policies again.
	maxStreamAge = 10 * time.Minute
	// retryAfter is the reconnect delay suggested to clients, in milliseconds.
	retryAfter = 3000
	// replayPage is how many missed events are read at a time.
	replayPage = 500
)

// Event names on the stream.
const (
	eventChange = "change"
	eventResync = "resync"
)

// Register adds the stream operation to api.
func Register(api *httpapi.API, f *Feed) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "streamChanges", Method: http.MethodGet, Path: "/orgs/{org}/changes",
		Summary: "Stream changes to the environments the caller can read", Tags: []string{"environments"},
		Security: httpapi.SessionOrMachineAuth,
		Description: "Server-Sent Events for envarkd. A change event names the project, environment and changed keys, never values; " +
			"the client refetches the environment. Each event id can be sent back as Last-Event-ID to resume after a disconnect. " +
			"A resync event means every followed environment must be refetched: missed events are no longer kept, " +
			"or the caller's path policies changed, so keys it could read may no longer be readable; the stream then ends. " +
			"A comment line is sent every 20 seconds, and the server ends the stream after about 10 minutes; reconnect with Last-Event-ID.",
		Responses: map[string]*huma.Response{
			"200": {
				Description: "text/event-stream of change and resync events",
				Content: map[string]*huma.MediaType{"text/event-stream": {Schema: &huma.Schema{
					Type:        huma.TypeString,
					Description: "event: change, data: ChangeEvent as JSON; event: resync, data: ResyncEvent as JSON",
				}}},
			},
		},
	}, f.stream)
	// Name the event bodies in the contract.
	api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[ChangeEvent](), true, "")
	api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[ResyncEvent](), true, "")
}

// StreamChangesInput selects what to follow.
type StreamChangesInput struct {
	Org         string   `path:"org" doc:"Organization slug"`
	Env         []string `query:"env" doc:"Environments to follow, as project/env; all readable environments when omitted"`
	LastEventID string   `header:"Last-Event-ID" doc:"Id of the last event received, to resume after it"`
}

func (f *Feed) stream(ctx context.Context, in *StreamChangesInput) (*huma.StreamResponse, error) {
	acc, err := f.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	filter, bad := parseEnvFilter(in.Env)
	if bad >= 0 {
		return nil, apierr.Invalid(apierr.Field(fmt.Sprintf("query.env[%d]", bad), "invalid_env", "write project/env"))
	}
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/event-stream")
		hctx.SetHeader("Cache-Control", "no-store")
		// Nginx in front of the server must not buffer the stream.
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetStatus(http.StatusOK)
		s := &sse{w: hctx.BodyWriter()}
		if rw, ok := s.w.(http.ResponseWriter); ok {
			s.rc = http.NewResponseController(rw)
		}
		// The caller's credentials and path policies are checked again on
		// every heartbeat: a revoked login ends the stream, and changed path
		// policies send a resync event before ending it.
		refresh := func(ctx context.Context) (*policy.Access, error) {
			if f.Recheck != nil {
				p, err := f.Recheck(hctx)
				if err != nil {
					return nil, err
				}
				ctx = auth.WithPrincipal(ctx, p)
			}
			return f.Access.ForOrg(ctx, in.Org)
		}
		f.serve(hctx.Context(), s, acc, filter, in.LastEventID, refresh)
	}}, nil
}

// serve runs one client stream until it ends. refresh, when set, reloads the
// caller's access on every heartbeat; the stream ends when it fails.
func (f *Feed) serve(ctx context.Context, s *sse, acc *policy.Access, filter envFilter, lastID string, refresh func(context.Context) (*policy.Access, error)) {
	sub := f.hub.subscribe(acc.Org.ID)
	defer f.hub.unsubscribe(sub)
	if s.retry(retryAfter) != nil {
		return
	}
	seen := ""
	if lastID != "" {
		var ok bool
		seen, ok = f.replay(ctx, s, acc, filter, lastID)
		if !ok {
			return
		}
	}
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	// Spread reconnects of many clients over a minute.
	end := time.NewTimer(maxStreamAge + time.Duration(rand.Int64N(int64(time.Minute))))
	defer end.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-end.C:
			return
		case <-sub.lost:
			return
		case <-tick.C:
			if refresh != nil {
				next, err := refresh(ctx)
				if err != nil {
					return
				}
				// A withdrawn or narrowed permission sends no change event:
				// the client is told to read again, which drops what it may
				// no longer read, and the stream ends; the next one follows
				// the new path policies from the start.
				if next.Paths.Fingerprint() != acc.Paths.Fingerprint() {
					_ = s.event("", eventResync, ResyncEvent{Reason: "access_changed"})
					return
				}
				acc = next
			}
			if s.comment("ping") != nil {
				return
			}
		case ev := <-sub.ch:
			if seen != "" && compareIDs(ev.ID, seen) <= 0 {
				continue
			}
			if out, ok := visible(acc.Paths, filter, ev); ok {
				if s.event(ev.ID, eventChange, out) != nil {
					return
				}
			}
		}
	}
}

// replay sends the kept events after lastID, or a resync event when some
// may be gone. It returns the id of the newest event replayed, and false
// when the stream should end.
func (f *Feed) replay(ctx context.Context, s *sse, acc *policy.Access, filter envFilter, lastID string) (string, bool) {
	if _, ok := parseID(lastID); !ok {
		return "", s.event("", eventResync, ResyncEvent{Reason: "invalid_event_id"}) == nil
	}
	oldest, err := f.hub.src.Oldest(ctx)
	if err != nil {
		f.Log.WarnContext(ctx, "read change stream", "err", err)
		return "", false
	}
	if oldest == "" || compareIDs(lastID, oldest) < 0 {
		return "", s.event("", eventResync, ResyncEvent{Reason: "history_trimmed"}) == nil
	}
	seen := lastID
	for {
		evs, err := f.hub.src.After(ctx, seen, replayPage)
		if err != nil {
			f.Log.WarnContext(ctx, "replay change stream", "err", err)
			return "", false
		}
		for _, ev := range evs {
			seen = ev.ID
			if ev.Org != acc.Org.ID {
				continue
			}
			if out, ok := visible(acc.Paths, filter, ev); ok {
				if s.event(ev.ID, eventChange, out) != nil {
					return "", false
				}
			}
		}
		if len(evs) < replayPage {
			return seen, true
		}
	}
}

// sse writes Server-Sent Events.
type sse struct {
	w io.Writer
	// rc flushes and sets write deadlines; nil when w is not an HTTP response.
	rc *http.ResponseController
}

// writeTimeout bounds each write, so a client that stops reading cannot
// hold the stream; it also lifts the server's overall write timeout.
const writeTimeout = 15 * time.Second

func (s *sse) write(b []byte) error {
	if s.rc != nil {
		_ = s.rc.SetWriteDeadline(time.Now().Add(writeTimeout))
	}
	if _, err := s.w.Write(b); err != nil {
		return err
	}
	if s.rc != nil {
		return s.rc.Flush()
	}
	return nil
}

func (s *sse) retry(ms int) error { return s.write(fmt.Appendf(nil, "retry: %d\n\n", ms)) }

func (s *sse) comment(text string) error { return s.write([]byte(": " + text + "\n\n")) }

// event writes one event. JSON never contains a raw line break, so data fits
// on one line.
func (s *sse) event(id, name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	var out []byte
	if id != "" {
		out = append(out, "id: "+id+"\n"...)
	}
	out = append(out, "event: "+name+"\n"...)
	out = append(out, "data: "...)
	out = append(out, b...)
	out = append(out, "\n\n"...)
	return s.write(out)
}
