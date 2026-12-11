package changefeed

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

func rule(t *testing.T, project uuid.UUID, scope string, actions ...policy.Action) policy.Rule {
	t.Helper()
	sc, err := policy.ParseScope(scope)
	if err != nil {
		t.Fatal(err)
	}
	return policy.Rule{ID: uuid.NewV7(), ProjectID: project, Scope: sc, Actions: actions}
}

func keysOf(ev ChangeEvent) string {
	var parts []string
	for _, k := range ev.Keys {
		parts = append(parts, k.Folder+" "+k.Key)
	}
	return strings.Join(parts, ",")
}

func TestVisibleFollowsPathPolicies(t *testing.T) {
	api, web := uuid.NewV7(), uuid.NewV7()
	paths := policy.NewPaths([]policy.Rule{
		rule(t, api, "prod:/ai/*", policy.ActionList, policy.ActionRead),
		rule(t, api, "dev:/*", policy.ActionRead),
		rule(t, web, "prod:/STRIPE_KEY", policy.ActionList),
	})
	ev := func(project uuid.UUID, name, env string, keys ...[2]string) event {
		return event{ID: "1-0", record: record{ProjectID: project, Project: name, Env: env, Keys: keys}}
	}

	// Only the keys the client may list are named.
	out, ok := visible(paths, nil, ev(api, "api", "prod", [2]string{"/ai", "OPENAI"}, [2]string{"/payment", "STRIPE"}, [2]string{"/ai/vision", "TOKEN"}))
	if !ok || keysOf(out) != "/ai OPENAI,/ai/vision TOKEN" || out.Project != "api" || out.Environment != "prod" {
		t.Fatalf("prod change = %+v, %v", out, ok)
	}
	// A change outside the client's paths is not its business.
	if out, ok := visible(paths, nil, ev(api, "api", "prod", [2]string{"/payment", "STRIPE"})); ok {
		t.Fatalf("payment change leaked: %+v", out)
	}
	// Every action implies listing.
	if _, ok := visible(paths, nil, ev(api, "api", "dev", [2]string{"/", "DB_URL"})); !ok {
		t.Fatal("read policy does not see dev")
	}
	// A single-key policy sees that key only.
	if _, ok := visible(paths, nil, ev(web, "web", "prod", [2]string{"/", "OTHER"})); ok {
		t.Fatal("single-key policy sees another key")
	}
	if out, ok := visible(paths, nil, ev(web, "web", "prod", [2]string{"/", "STRIPE_KEY"})); !ok || keysOf(out) != "/ STRIPE_KEY" {
		t.Fatalf("single-key change = %+v, %v", out, ok)
	}
	// Another project, or one the client has no policy on, never shows.
	if _, ok := visible(paths, nil, ev(uuid.NewV7(), "other", "prod", [2]string{"/", "X"})); ok {
		t.Fatal("unknown project visible")
	}

	// Deleting an environment reaches clients that see it.
	del := event{ID: "2-0", record: record{ProjectID: api, Project: "api", Env: "prod", Deleted: true}}
	if out, ok := visible(paths, nil, del); !ok || !out.Deleted || len(out.Keys) != 0 {
		t.Fatalf("deletion = %+v, %v", out, ok)
	}
	del.Env = "staging"
	if _, ok := visible(paths, nil, del); ok {
		t.Fatal("deletion of an unseen environment visible")
	}

	// The env filter narrows further.
	filter, bad := parseEnvFilter([]string{"api/dev"})
	if bad != -1 {
		t.Fatal(bad)
	}
	if _, ok := visible(paths, filter, ev(api, "api", "prod", [2]string{"/ai", "OPENAI"})); ok {
		t.Fatal("filtered environment visible")
	}
	if _, ok := visible(paths, filter, ev(api, "api", "dev", [2]string{"/", "DB_URL"})); !ok {
		t.Fatal("followed environment hidden")
	}
}

func TestParseEnvFilter(t *testing.T) {
	f, bad := parseEnvFilter([]string{"api/dev,api/prod", " web/staging "})
	if bad != -1 || len(f) != 3 || !f.allows("web", "staging") || f.allows("web", "prod") {
		t.Fatalf("filter = %v, %d", f, bad)
	}
	if _, bad := parseEnvFilter([]string{"api/dev", "nope"}); bad != 1 {
		t.Fatalf("bad index %d", bad)
	}
	if _, bad := parseEnvFilter([]string{"API/dev"}); bad != 0 {
		t.Fatalf("upper-case project accepted")
	}
	if f, _ := parseEnvFilter(nil); !f.allows("any", "env") {
		t.Fatal("empty filter is not open")
	}
}

func TestCompareIDs(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1-0", "1-0", 0},
		{"1-1", "1-0", 1},
		{"9-0", "10-0", -1},
		{"1733900000000-5", "1733900000001-0", -1},
		{"junk", "1-0", -1},
	}
	for _, c := range cases {
		if got := compareIDs(c.a, c.b); got != c.want {
			t.Errorf("compareIDs(%s, %s) = %d", c.a, c.b, got)
		}
	}
}

// memSource is a stream in memory.
type memSource struct {
	mu     sync.Mutex
	events []event
}

// Run delivers nothing; tests call the hub's callbacks themselves.
func (m *memSource) Run(ctx context.Context, _ func(event), _ func()) {
	<-ctx.Done()
}

func (m *memSource) After(_ context.Context, id string, count int64) ([]event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []event
	for _, ev := range m.events {
		if compareIDs(ev.ID, id) > 0 && int64(len(out)) < count {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (m *memSource) Oldest(context.Context) (string, error) {
	if len(m.events) == 0 {
		return "", nil
	}
	return m.events[0].ID, nil
}

func (m *memSource) Newest(context.Context) (string, error) {
	if len(m.events) == 0 {
		return "", nil
	}
	return m.events[len(m.events)-1].ID, nil
}

func TestHubDispatchesOncePerOrgInOrder(t *testing.T) {
	src := &memSource{events: []event{{ID: "5-0"}}}
	h := newHub(src, slog.Default())
	acme, other := uuid.NewV7(), uuid.NewV7()
	a := h.subscribe(acme)
	b := h.subscribe(other)
	h.subscribed() // first subscription: starts after the newest kept event
	if h.last != "5-0" {
		t.Fatalf("last = %q", h.last)
	}
	h.dispatch(event{ID: "6-0", record: record{Org: acme, Project: "api"}})
	h.dispatch(event{ID: "6-0", record: record{Org: acme, Project: "api"}}) // duplicate
	h.dispatch(event{ID: "4-0", record: record{Org: acme, Project: "old"}}) // already past
	h.dispatch(event{ID: "7-0", record: record{Org: other, Project: "web"}})
	if len(a.ch) != 1 || len(b.ch) != 1 {
		t.Fatalf("queued %d for acme, %d for other", len(a.ch), len(b.ch))
	}
	if ev := <-a.ch; ev.Project != "api" {
		t.Fatalf("acme got %+v", ev)
	}

	// After a lost connection, the hub catches up on what was published meanwhile.
	src.events = append(src.events, event{ID: "8-0", record: record{Org: acme, Project: "missed"}}, event{ID: "9-0", record: record{Org: acme, Project: "missed-too"}})
	h.subscribed()
	if len(a.ch) != 2 || h.last != "9-0" {
		t.Fatalf("after catch-up: %d queued, last %q", len(a.ch), h.last)
	}

	// A client that falls too far behind loses its stream.
	h.unsubscribe(b)
	slow := h.subscribe(acme)
	for i := range subBuffer + 1 {
		h.dispatch(event{ID: fmt.Sprintf("100-%d", i), record: record{Org: acme}})
	}
	select {
	case <-slow.lost:
	default:
		t.Fatal("overflowing client not told")
	}
}

func TestReplayResumesOrResyncs(t *testing.T) {
	api := uuid.NewV7()
	org := gen.Org{ID: uuid.NewV7(), Slug: "acme"}
	acc := &policy.Access{Org: org, Paths: policy.NewPaths([]policy.Rule{rule(t, api, "dev:/*", policy.ActionRead)})}
	src := &memSource{events: []event{
		{ID: "10-0", record: record{Org: org.ID, ProjectID: api, Project: "api", Env: "dev", Keys: [][2]string{{"/", "A"}}, At: time.Unix(10, 0)}},
		{ID: "11-0", record: record{Org: uuid.NewV7(), ProjectID: api, Project: "api", Env: "dev", Keys: [][2]string{{"/", "B"}}}},
		{ID: "12-0", record: record{Org: org.ID, ProjectID: api, Project: "api", Env: "prod", Keys: [][2]string{{"/", "C"}}}},
		{ID: "13-0", record: record{Org: org.ID, ProjectID: api, Project: "api", Env: "dev", Keys: [][2]string{{"/", "D"}}}},
	}}
	f := &Feed{Log: slog.Default(), hub: newHub(src, slog.Default())}

	var buf bytes.Buffer
	seen, ok := f.replay(context.Background(), &sse{w: &buf}, acc, nil, "10-0")
	if !ok || seen != "13-0" {
		t.Fatalf("replay = %q, %v", seen, ok)
	}
	// Only 13-0 is after 10-0, in the organization and readable.
	want := "id: 13-0\nevent: change\ndata: {\"project\":\"api\",\"environment\":\"dev\",\"keys\":[{\"folder\":\"/\",\"key\":\"D\"}],\"at\":\"0001-01-01T00:00:00Z\"}\n\n"
	if buf.String() != want {
		t.Fatalf("replayed:\n%s\nwant:\n%s", buf.String(), want)
	}

	// Events older than what is kept may be lost: the client must refetch.
	buf.Reset()
	if _, ok := f.replay(context.Background(), &sse{w: &buf}, acc, nil, "9-0"); !ok || buf.String() != "event: resync\ndata: {\"reason\":\"history_trimmed\"}\n\n" {
		t.Fatalf("trimmed history: %q", buf.String())
	}
	buf.Reset()
	if _, ok := f.replay(context.Background(), &sse{w: &buf}, acc, nil, "garbage"); !ok || !strings.Contains(buf.String(), "invalid_event_id") {
		t.Fatalf("invalid id: %q", buf.String())
	}
}
