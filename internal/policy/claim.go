package policy

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// CodeSingleUseSpent refuses a use of an object a single-use grant was
// already used on, by a request that ran at the same time.
const CodeSingleUseSpent = "single_use_spent"

// Claim records the uses of single-use grants that checks through Use*
// noted, with q, which should be the transaction of the action itself so
// that a failed action uses nothing. A grant used on every object in its
// scope is deleted and recorded in the audit log. When another request used
// one of the objects first, Claim fails and the action must not happen.
func (a *Access) Claim(ctx context.Context, q *gen.Queries) error {
	// Background work, such as automatic rotation, acts without paths.
	if a == nil || a.Paths == nil {
		return nil
	}
	uses := a.Paths.TakePending()
	if len(uses) == 0 {
		return nil
	}
	var touched []uuid.UUID
	for _, u := range uses {
		if !a.Paths.claim(u) {
			continue
		}
		// A grant taken back or used up by a request at the same time is gone.
		if _, err := q.LockPathPolicy(ctx, u.Policy); db.IsNotFound(err) {
			return spent()
		} else if err != nil {
			return err
		}
		n, err := q.ClaimPathPolicyUse(ctx, gen.ClaimPathPolicyUseParams{PolicyID: u.Policy, Object: u.Object})
		if err != nil {
			return err
		}
		if n == 0 {
			return spent()
		}
		a.Paths.SetUsed(u.Policy, u.Object)
		if !slices.Contains(touched, u.Policy) {
			touched = append(touched, u.Policy)
		}
	}
	for _, id := range touched {
		if err := a.spend(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func spent() error {
	return apierr.New(http.StatusConflict, CodeSingleUseSpent, "the single-use grant was used on this already")
}

// spend deletes a single-use grant once every object in its scope was used.
func (a *Access) spend(ctx context.Context, q *gen.Queries, id uuid.UUID) error {
	p, err := q.GetPathPolicyForUse(ctx, id)
	if err != nil {
		return err
	}
	objects, err := q.ListProjectObjects(ctx, p.ProjectID)
	if err != nil {
		return err
	}
	used, err := q.ListPathPolicyUses(ctx, []uuid.UUID{id})
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, u := range used {
		done[u.Object] = true
	}
	inScope := ScopeObjects(p.Scope)
	for _, o := range objects {
		if inScope(o) && !done[o] {
			return nil
		}
	}
	if err := q.DeletePathPolicy(ctx, gen.DeletePathPolicyParams{OrgID: p.OrgID, ID: id}); err != nil {
		return err
	}
	return audit.Record(ctx, q, audit.Event{
		OrgID: &p.OrgID, Action: audit.ActionPolicyUsedUp, ResourceType: "project", Resource: p.ProjectName,
		Detail: map[string]any{"subject_type": p.SubjectType, "subject_id": p.SubjectID.String(), "subject": p.SubjectName, "scope": p.Scope, "actions": p.Actions},
	})
}

// ScopeObjects reports which objects (as KeyObject and NamedObject name
// them) a scope covers.
func ScopeObjects(scope string) func(object string) bool {
	if ResourceKind(scope) != "" {
		kind, name, ok := ParseResourceScope(scope)
		return func(o string) bool {
			return ok && (o == NamedObject(kind, name) || (name == "*" && strings.HasPrefix(o, string(kind)+":")))
		}
	}
	sc, err := ParseScope(scope)
	return func(o string) bool {
		env, folder, key, ok := parseKeyObject(o)
		return err == nil && ok && sc.Matches(env, folder, key)
	}
}

// parseKeyObject splits secret:<env>:<folder>/<key>.
func parseKeyObject(o string) (env, folder, key string, ok bool) {
	rest, ok := strings.CutPrefix(o, "secret:")
	if !ok {
		return "", "", "", false
	}
	env, path, ok := strings.Cut(rest, ":")
	j := strings.LastIndexByte(path, '/')
	if !ok || j < 0 {
		return "", "", "", false
	}
	folder, key = path[:j], path[j+1:]
	if folder == "" {
		folder = "/"
	}
	return env, folder, key, true
}
