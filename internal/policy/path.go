package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"uuid"

	"github.com/FooFishes/EnvArk/internal/auth"
)

// Action is something a path policy allows on keys.
type Action string

const (
	ActionList     Action = "list"
	ActionRead     Action = "read"
	ActionWrite    Action = "write"
	ActionDelete   Action = "delete"
	ActionRollback Action = "rollback"
)

// AllActions in display order.
var AllActions = []Action{ActionList, ActionRead, ActionWrite, ActionDelete, ActionRollback}

// Scope is a parsed "environment:path" pattern.
//
//	prod:/*            every key in prod
//	prod:/ai/*         keys in /ai and its subfolders
//	*:/ai/*            the same in every environment
//	prod:/ai/OPENAI    one key, OPENAI, in folder /ai
//	prod:/OPENAI       one key in the root folder
type Scope struct {
	Env    string // environment name, or "*"
	Folder string // folder the pattern starts at, "/" for the root
	Key    string // a single key; empty when the pattern covers a subtree
}

var errScope = errors.New("scope must look like env:/folder/* or env:/folder/KEY")

// ParseScope parses an "env:path" pattern.
func ParseScope(s string) (Scope, error) {
	env, path, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || env == "" || !strings.HasPrefix(path, "/") {
		return Scope{}, errScope
	}
	if env != "*" && !validName(env) {
		return Scope{}, errScope
	}
	if path == "/*" {
		return Scope{Env: env, Folder: "/"}, nil
	}
	if folder, ok := strings.CutSuffix(path, "/*"); ok {
		if !ValidFolderPath(folder) {
			return Scope{}, errScope
		}
		return Scope{Env: env, Folder: folder}, nil
	}
	i := strings.LastIndexByte(path, '/')
	folder, key := path[:i], path[i+1:]
	if folder == "" {
		folder = "/"
	}
	if !ValidFolderPath(folder) || !ValidKey(key) {
		return Scope{}, errScope
	}
	return Scope{Env: env, Folder: folder, Key: key}, nil
}

func (s Scope) String() string {
	if s.Key != "" {
		if s.Folder == "/" {
			return s.Env + ":/" + s.Key
		}
		return s.Env + ":" + s.Folder + "/" + s.Key
	}
	if s.Folder == "/" {
		return s.Env + ":/*"
	}
	return s.Env + ":" + s.Folder + "/*"
}

func (s Scope) matchesEnv(env string) bool { return s.Env == "*" || s.Env == env }

// coversFolder reports whether every key in folder (and below) is in scope.
func (s Scope) coversFolder(folder string) bool {
	return s.Key == "" && IsWithin(folder, s.Folder)
}

// Matches reports whether a key in env/folder is in scope.
func (s Scope) Matches(env, folder, key string) bool {
	if !s.matchesEnv(env) {
		return false
	}
	if s.Key != "" {
		return s.Folder == folder && s.Key == key
	}
	return IsWithin(folder, s.Folder)
}

// touchesFolder reports whether the scope reaches into folder at all, either
// covering keys in it or leading to deeper folders, so the folder must be
// shown for navigation.
func (s Scope) touchesFolder(folder string) bool {
	return IsWithin(folder, s.Folder) || IsWithin(s.Folder, folder)
}

// IsWithin reports whether folder is base or one of its descendants.
func IsWithin(folder, base string) bool {
	if base == "/" || folder == base {
		return true
	}
	return strings.HasPrefix(folder, base+"/")
}

// Rule is one path policy as the evaluator sees it.
type Rule struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Scope     Scope
	Actions   []Action
	// Kind is set for a policy on named resources (KMS keys, certificates),
	// with Name "*" or a resource name. Scope is then unused and Actions
	// holds actions of the kind.
	Kind Kind
	Name string
	// SingleUse marks a grant taken back after its first use. It counts
	// only where no other rule allows the same, and listing is no use.
	SingleUse bool
}

// allows reports whether the rule grants want. Every action implies list.
func (r Rule) allows(want Action) bool {
	if want == ActionList {
		return len(r.Actions) > 0
	}
	return slices.Contains(r.Actions, want)
}

// Paths evaluates the path policies that apply to one subject.
//
// A single-use rule (临时授权, 单次有效) allows each object in its scope
// once: one key, KMS key, certificate, issuing template or database
// connection. It counts only for actions on one object and for listing,
// never for manage or for actions on a whole folder or environment. A check
// through Use* notes the object when only a single-use rule allows it;
// Access.Claim then records those uses.
type Paths struct {
	rules     map[uuid.UUID][]Rule
	resources map[Kind]map[uuid.UUID][]resourceRule

	// used holds the objects each single-use rule has been used on.
	used map[uuid.UUID]map[string]bool

	mu      sync.Mutex
	pending []Use
	// claimed holds the uses this request claimed; they stay allowed for
	// the rest of it, as when one batch changes a key twice.
	claimed map[Use]bool

	// agent, when set, narrows every answer to an agent's authorization.
	agent *auth.Agent
}

// agentAllows reports whether the caller, if it is an agent, may do action
// in the environment at all. Agents never delete or roll back keys.
func (p *Paths) agentAllows(project uuid.UUID, env string, action Action) bool {
	if p.agent == nil {
		return true
	}
	if !p.agent.AllowsEnv(project, env) {
		return false
	}
	switch action {
	case ActionList:
		return true
	case ActionRead, ActionWrite:
		// Reading is what referencing another key needs; no operation open
		// to agents returns a value.
		return p.agent.Write
	}
	return false
}

// Use is an object a check relied on a single-use rule for.
type Use struct {
	Policy uuid.UUID
	Object string
}

// KeyObject names a key as an object of single-use rules.
func KeyObject(env, folder, key string) string {
	if folder == "/" {
		folder = ""
	}
	return "secret:" + env + ":" + folder + "/" + key
}

// NamedObject names a KMS key, certificate, template or database connection.
func NamedObject(k Kind, name string) string { return string(k) + ":" + name }

// SingleUse lists the single-use rules.
func (p *Paths) SingleUse() []uuid.UUID {
	var out []uuid.UUID
	for _, rs := range p.rules {
		for _, r := range rs {
			if r.SingleUse {
				out = append(out, r.ID)
			}
		}
	}
	for _, byProject := range p.resources {
		for _, rs := range byProject {
			for _, r := range rs {
				if r.singleUse {
					out = append(out, r.id)
				}
			}
		}
	}
	return out
}

// Fingerprint is the same for two loads of the same grants and changes when
// a rule is added, changed or taken back, or a single-use rule is used up,
// so a long-running stream can tell that its caller's access changed.
func (p *Paths) Fingerprint() string {
	var lines []string
	for _, rs := range p.rules {
		for _, r := range rs {
			lines = append(lines, fmt.Sprintf("r %s %s %s %v %t", r.ID, r.ProjectID, r.Scope, r.Actions, r.SingleUse))
		}
	}
	for kind, byProject := range p.resources {
		for project, rs := range byProject {
			for _, r := range rs {
				lines = append(lines, fmt.Sprintf("n %s %s %s %s %v %t", kind, project, r.id, r.name, r.actions, r.singleUse))
			}
		}
	}
	p.mu.Lock()
	for id, objects := range p.used {
		for o := range objects {
			lines = append(lines, fmt.Sprintf("u %s %s", id, o))
		}
	}
	p.mu.Unlock()
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// SetUsed records the objects single-use rules have been used on.
func (p *Paths) SetUsed(policy uuid.UUID, object string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.used == nil {
		p.used = map[uuid.UUID]map[string]bool{}
	}
	if p.used[policy] == nil {
		p.used[policy] = map[string]bool{}
	}
	p.used[policy][object] = true
}

func (p *Paths) usedOn(policy uuid.UUID, object string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used[policy][object] && !p.claimed[Use{Policy: policy, Object: object}]
}

// claim marks u as claimed by this request; false when it already was.
func (p *Paths) claim(u Use) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.claimed[u] {
		return false
	}
	if p.claimed == nil {
		p.claimed = map[Use]bool{}
	}
	p.claimed[u] = true
	return true
}

// TakePending returns the uses noted so far and forgets them.
func (p *Paths) TakePending() []Use {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.pending
	p.pending = nil
	return out
}

func (p *Paths) note(u Use) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !slices.Contains(p.pending, u) {
		p.pending = append(p.pending, u)
	}
}

// once decides a check that no lasting rule allows: the first single-use
// candidate allows it, noted as a use when note is set. Listing is no use.
func (p *Paths) once(action Action, candidates []Use, note bool) bool {
	if len(candidates) == 0 {
		return false
	}
	if note && action != ActionList {
		p.note(candidates[0])
	}
	return true
}

// NewPaths groups rules by project. Rules whose scope fails to parse are skipped.
func NewPaths(rules []Rule) *Paths {
	p := &Paths{rules: map[uuid.UUID][]Rule{}, resources: map[Kind]map[uuid.UUID][]resourceRule{}}
	for _, r := range rules {
		if r.Kind != "" {
			if p.resources[r.Kind] == nil {
				p.resources[r.Kind] = map[uuid.UUID][]resourceRule{}
			}
			p.resources[r.Kind][r.ProjectID] = append(p.resources[r.Kind][r.ProjectID], resourceRule{id: r.ID, name: r.Name, actions: r.Actions, singleUse: r.SingleUse})
			continue
		}
		p.rules[r.ProjectID] = append(p.rules[r.ProjectID], r)
	}
	return p
}

// Projects returns the projects any rule mentions, policies on KMS keys and
// certificates included.
func (p *Paths) Projects() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p.rules))
	seen := map[uuid.UUID]bool{}
	add := func(id uuid.UUID) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for id := range p.rules {
		add(id)
	}
	for _, byProject := range p.resources {
		for id := range byProject {
			add(id)
		}
	}
	return out
}

// Any reports whether the subject holds any rule at all.
func (p *Paths) Any() bool { return len(p.Projects()) > 0 }

// SeesProject reports whether any rule names the project, so a caller who
// may only use its KMS keys or certificates still finds the project.
func (p *Paths) SeesProject(project uuid.UUID) bool {
	if !p.agent.AllowsProject(project) {
		return false
	}
	if len(p.rules[project]) > 0 {
		return true
	}
	for _, byProject := range p.resources {
		if len(byProject[project]) > 0 {
			return true
		}
	}
	return false
}

// SeesEnv reports whether any rule reaches into the environment.
func (p *Paths) SeesEnv(project uuid.UUID, env string) bool {
	if !p.agent.AllowsEnv(project, env) {
		return false
	}
	for _, r := range p.rules[project] {
		if r.Scope.matchesEnv(env) {
			return true
		}
	}
	return false
}

// SeesFolder reports whether a folder should be listed for navigation.
func (p *Paths) SeesFolder(project uuid.UUID, env, folder string) bool {
	if !p.agent.AllowsEnv(project, env) {
		return false
	}
	for _, r := range p.rules[project] {
		if r.Scope.matchesEnv(env) && r.Scope.touchesFolder(folder) {
			return true
		}
	}
	return false
}

// Can reports whether action is allowed on one key.
func (p *Paths) Can(project uuid.UUID, env, folder, key string, action Action) bool {
	return p.key(project, env, folder, key, action, true, false)
}

// UseKey is Can for doing action on the key now: when only a single-use
// rule allows it, the use is noted for Access.Claim.
func (p *Paths) UseKey(project uuid.UUID, env, folder, key string, action Action) bool {
	return p.key(project, env, folder, key, action, true, true)
}

// CanLasting is Can without single-use rules, for what keeps acting on the
// key later, such as automatic rotation.
func (p *Paths) CanLasting(project uuid.UUID, env, folder, key string, action Action) bool {
	return p.key(project, env, folder, key, action, false, false)
}

func (p *Paths) key(project uuid.UUID, env, folder, key string, action Action, single, note bool) bool {
	if !p.agentAllows(project, env, action) {
		return false
	}
	object := KeyObject(env, folder, key)
	var candidates []Use
	for _, r := range p.rules[project] {
		if !r.allows(action) || !r.Scope.Matches(env, folder, key) {
			continue
		}
		if !r.SingleUse {
			return true
		}
		if single && (action == ActionList || !p.usedOn(r.ID, object)) {
			candidates = append(candidates, Use{Policy: r.ID, Object: object})
		}
	}
	return p.once(action, candidates, note)
}

// CanFolder reports whether action is allowed on every key that is or will be
// in folder (for example creating keys or subfolders there). Single-use
// rules count only for listing.
func (p *Paths) CanFolder(project uuid.UUID, env, folder string, action Action) bool {
	if !p.agentAllows(project, env, action) {
		return false
	}
	for _, r := range p.rules[project] {
		if r.allows(action) && r.Scope.matchesEnv(env) && r.Scope.coversFolder(folder) && (!r.SingleUse || action == ActionList) {
			return true
		}
	}
	return false
}

// CanEnvironment reports whether action is allowed on the whole environment.
func (p *Paths) CanEnvironment(project uuid.UUID, env string, action Action) bool {
	return p.CanFolder(project, env, "/", action)
}

// CanProject reports whether action is allowed on every environment of the
// project, which is what creating or deleting environments requires. For an
// agent the answer is about the user it acts for, once every environment is
// part of the authorization; what the agent may do there is asked separately.
func (p *Paths) CanProject(project uuid.UUID, action Action) bool {
	if !p.agent.AllowsAllEnvs(project) {
		return false
	}
	for _, r := range p.rules[project] {
		if r.allows(action) && r.Scope.Env == "*" && r.Scope.coversFolder("/") && (!r.SingleUse || action == ActionList) {
			return true
		}
	}
	return false
}

// ValidName reports whether s is a valid project, environment or folder
// segment name: lowercase letters, digits and hyphens, starting with a letter
// or digit, at most 63 characters.
func ValidName(s string) bool { return validName(s) }

func validName(s string) bool {
	if len(s) == 0 || len(s) > 63 || s[0] == '-' {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// ValidFolderPath reports whether p is "/" or "/seg/seg" with valid segments.
func ValidFolderPath(p string) bool {
	if p == "/" {
		return true
	}
	if !strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || len(p) > 255 {
		return false
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if !validName(seg) {
			return false
		}
	}
	return true
}

// ValidKey reports whether k can be used as an environment variable name.
func ValidKey(k string) bool {
	if len(k) == 0 || len(k) > 255 {
		return false
	}
	for i := range len(k) {
		c := k[i]
		letter := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
		if !letter && (i == 0 || !(c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// ParentFolder returns the parent of a folder path ("/" for top-level folders).
func ParentFolder(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i <= 0 {
		return "/"
	}
	return p[:i]
}
