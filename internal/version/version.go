// Package version lets a form refuse to overwrite a change another user
// made while it was open. A resource that a form edits carries a version:
// a hash of the fields the form can change. The client sends the version it
// read with the change; the server refuses the change with 409 stale when
// the fields have changed since. Fields that change by themselves, such as
// the last run, are left out of the hash, so they never cause a refusal.
package version

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/FooFishes/EnvArk/internal/apierr"
)

// Of is the version of a resource whose editable fields are fields. An
// empty list, an empty object and a missing one count as the same value,
// as a resource may hold either after a save and a reload.
func Of(fields ...any) string {
	data, err := json.Marshal(fields)
	if err != nil {
		panic("version: fields must marshal to JSON: " + err.Error())
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		panic("version: " + err.Error())
	}
	data, _ = json.Marshal(normalize(v))
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func normalize(v any) any {
	switch v := v.(type) {
	case []any:
		if len(v) == 0 {
			return nil
		}
		for i := range v {
			v[i] = normalize(v[i])
		}
	case map[string]any:
		for k, e := range v {
			if e = normalize(e); e == nil {
				delete(v, k)
			} else {
				v[k] = e
			}
		}
		if len(v) == 0 {
			return nil
		}
	}
	return v
}

// Check refuses a change made from version read when the resource's
// version is now current. An empty read skips the check: API clients that
// do not send a version overwrite.
func Check(read, current string) error {
	if read == "" || read == current {
		return nil
	}
	return apierr.Conflict(apierr.CodeStale, "changed by someone else since it was read")
}

// Field is the version of a resource in a response.
type Field struct {
	Version string `json:"version" doc:"Send it back with a change: the change is refused with 409 stale when someone changed the resource since"`
}

// Given is the version a change was made from, in a request body.
type Given struct {
	Version string `json:"version,omitempty" doc:"The version of the resource the change was made from; omitted, the change overwrites"`
}
