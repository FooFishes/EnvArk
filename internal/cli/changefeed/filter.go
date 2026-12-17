package changefeed

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/FooFishes/EnvArk/internal/policy"
)

// ChangeEvent tells a client that an environment it can read has changed.
type ChangeEvent struct {
	Project     string           `json:"project"`
	Environment string           `json:"environment"`
	Keys        []ChangeEventKey `json:"keys" doc:"Changed keys the caller may list: created, changed, renamed or deleted. Empty when the environment was deleted."`
	Deleted     bool             `json:"deleted,omitempty" doc:"The environment itself was deleted"`
	At          time.Time        `json:"at"`
}

// ChangeEventKey names a key, never its value.
type ChangeEventKey struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
}

// ResyncEvent asks the client to refetch every environment it follows,
// because events it missed are no longer kept, or because its path policies
// changed and keys it could read may no longer be readable.
type ResyncEvent struct {
	Reason string `json:"reason" enum:"history_trimmed,invalid_event_id,access_changed"`
}

// envFilter limits a stream to some environments, written project/env.
// An empty filter follows every environment of the organization.
type envFilter map[string]bool

// parseEnvFilter reads ?env=project/env values. It returns the index of the
// first malformed entry, or -1.
func parseEnvFilter(values []string) (envFilter, int) {
	f := envFilter{}
	for i, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			project, env, ok := strings.Cut(part, "/")
			if !ok || !policy.ValidName(project) || !policy.ValidName(env) {
				return nil, i
			}
			f[project+"/"+env] = true
		}
	}
	return f, -1
}

func (f envFilter) allows(project, env string) bool {
	return len(f) == 0 || f[project+"/"+env]
}

// visible returns what a client with these path policies may learn of ev:
// the changed keys it may list, or the deletion of an environment it can
// see. It reports false when the event is none of the client's business.
func visible(paths *policy.Paths, filter envFilter, ev event) (ChangeEvent, bool) {
	if !filter.allows(ev.Project, ev.Env) {
		return ChangeEvent{}, false
	}
	out := ChangeEvent{Project: ev.Project, Environment: ev.Env, Keys: []ChangeEventKey{}, At: ev.At}
	if ev.Deleted {
		out.Deleted = true
		return out, paths.SeesEnv(ev.ProjectID, ev.Env)
	}
	for _, k := range ev.Keys {
		if paths.Can(ev.ProjectID, ev.Env, k[0], k[1], policy.ActionList) {
			out.Keys = append(out.Keys, ChangeEventKey{Folder: k[0], Key: k[1]})
		}
	}
	return out, len(out.Keys) > 0
}

// streamID is a parsed Redis stream entry id, "<ms>-<seq>".
type streamID struct{ ms, seq uint64 }

func parseID(s string) (streamID, bool) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return streamID{}, false
	}
	ms, err1 := strconv.ParseUint(a, 10, 64)
	seq, err2 := strconv.ParseUint(b, 10, 64)
	if err1 != nil || err2 != nil {
		return streamID{}, false
	}
	return streamID{ms, seq}, true
}

// compareIDs orders two stream ids; malformed ids sort first.
func compareIDs(a, b string) int {
	x, okx := parseID(a)
	y, oky := parseID(b)
	switch {
	case !okx && !oky:
		return 0
	case !okx:
		return -1
	case !oky:
		return 1
	case x.ms != y.ms:
		return cmp.Compare(x.ms, y.ms)
	default:
		return cmp.Compare(x.seq, y.seq)
	}
}
