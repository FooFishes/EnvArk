package policy

import (
	"slices"
	"strings"
	"uuid"
)

// Kind is a kind of named resource inside a project that path policies grant
// by name rather than by path: KMS keys, hosted certificates and issuing
// templates of the private CAs, and database connections. Its scope is
// <kind>:* for every resource of the kind, or <kind>:<name> for one.
type Kind string

const (
	KindKMS      Kind = "kms"
	KindCert     Kind = "cert"
	KindTemplate Kind = "tpl"
	KindDB       Kind = "db"
)

// KMS actions a path policy grants on the KMS keys of its project.
const (
	// ActionSign signs digests and verifies signatures.
	ActionSign Action = "sign"
	// ActionCrypt encrypts and decrypts.
	ActionCrypt Action = "crypt"
	// ActionManage creates and deletes keys or certificates.
	ActionManage Action = "manage"
)

// Certificate actions a path policy grants on the hosted certificates of its project.
const (
	// ActionView lists and shows certificates and downloads them without private keys.
	ActionView Action = "view"
	// ActionPrivateKey downloads certificates with their private keys.
	ActionPrivateKey Action = "private_key"
)

// Template actions a path policy grants on the issuing templates of its project.
const (
	// ActionIssue issues certificates within the template.
	ActionIssue Action = "issue"
)

// Database actions a path policy grants on the database connections of its project.
const (
	// ActionCreds requests dynamic credentials (temporary accounts).
	ActionCreds Action = "creds"
)

// DBActions in display order. Manage adds, changes and deletes connections
// and their rotations.
var DBActions = []Action{ActionCreds, ActionManage}

// TemplateActions in display order.
var TemplateActions = []Action{ActionIssue}

// KMSActions in display order.
var KMSActions = []Action{ActionSign, ActionCrypt, ActionManage}

// CertActions in display order. Manage uploads, replaces and deletes.
var CertActions = []Action{ActionView, ActionPrivateKey, ActionManage}

// Actions lists the actions of each kind in display order.
var Actions = map[Kind][]Action{KindKMS: KMSActions, KindCert: CertActions, KindTemplate: TemplateActions, KindDB: DBActions}

// KMSPrefix starts the scope of a KMS policy: kms:* or kms:<key name>.
const KMSPrefix = "kms:"

// ResourceKind returns the kind a scope names, or "" for a secret scope. A
// secret scope always holds a path starting with "/", these never do.
func ResourceKind(s string) Kind {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		return ""
	}
	for k := range Actions {
		if strings.HasPrefix(s, string(k)+":") {
			return k
		}
	}
	return ""
}

// ParseResourceScope parses <kind>:* or <kind>:<name> and returns the kind
// and "*" or the name.
func ParseResourceScope(s string) (Kind, string, bool) {
	k := ResourceKind(s)
	if k == "" {
		return "", "", false
	}
	name := strings.TrimPrefix(strings.TrimSpace(s), string(k)+":")
	if name != "*" && !validName(name) {
		return "", "", false
	}
	return k, name, true
}

// ResourceScope is the scope string of a named resource, or of every
// resource of the kind for "*".
func ResourceScope(k Kind, name string) string { return string(k) + ":" + name }

// IsKMSScope reports whether s names KMS keys.
func IsKMSScope(s string) bool { return ResourceKind(s) == KindKMS }

// KMSScope is the scope string of a key, or of every key for "*".
func KMSScope(name string) string { return ResourceScope(KindKMS, name) }

// CertScope is the scope string of a certificate, or of every certificate for "*".
func CertScope(name string) string { return ResourceScope(KindCert, name) }

// DBScope is the scope string of a database connection, or of every connection for "*".
func DBScope(name string) string { return ResourceScope(KindDB, name) }

// TemplateScope is the scope string of an issuing template, or of every template for "*".
func TemplateScope(name string) string { return ResourceScope(KindTemplate, name) }

// resourceRule is a policy on named resources: its name ("*" for all) and actions.
type resourceRule struct {
	id        uuid.UUID
	name      string
	actions   []Action
	singleUse bool
}

// named returns the rules on resources of a kind in the project. An agent
// sees certificates and no other kind.
func (p *Paths) named(k Kind, project uuid.UUID) []resourceRule {
	if p.agent != nil && (k != KindCert || !p.agent.AllowsProject(project)) {
		return nil
	}
	return p.resources[k][project]
}

// CanNamed reports whether action is allowed on the named resource of the project.
func (p *Paths) CanNamed(k Kind, project uuid.UUID, name string, action Action) bool {
	return p.named1(k, project, name, action, false)
}

// UseNamed is CanNamed for doing action on the resource now: when only a
// single-use rule allows it, the use is noted for Access.Claim.
func (p *Paths) UseNamed(k Kind, project uuid.UUID, name string, action Action) bool {
	return p.named1(k, project, name, action, true)
}

func (p *Paths) named1(k Kind, project uuid.UUID, name string, action Action, note bool) bool {
	if p.agent != nil && action != ActionView {
		return false
	}
	object := NamedObject(k, name)
	var candidates []Use
	for _, r := range p.named(k, project) {
		if (r.name != "*" && r.name != name) || !slices.Contains(r.actions, action) {
			continue
		}
		if !r.singleUse {
			return true
		}
		// Managing is no single use.
		if action != ActionManage && !p.usedOn(r.id, object) {
			candidates = append(candidates, Use{Policy: r.id, Object: object})
		}
	}
	return p.once(action, candidates, note)
}

// CanAllNamed reports whether action is allowed on every resource of the kind in
// the project, including ones created later; creating one requires manage here.
// Single-use rules do not count.
func (p *Paths) CanAllNamed(k Kind, project uuid.UUID, action Action) bool {
	if p.agent != nil && action != ActionView {
		return false
	}
	for _, r := range p.named(k, project) {
		if r.name == "*" && !r.singleUse && slices.Contains(r.actions, action) {
			return true
		}
	}
	return false
}

// SeesNamed reports whether any policy names the resource.
func (p *Paths) SeesNamed(k Kind, project uuid.UUID, name string) bool {
	for _, r := range p.named(k, project) {
		if r.name == "*" || r.name == name {
			return true
		}
	}
	return false
}

// SeesAnyNamed reports whether any policy of the kind names the project.
func (p *Paths) SeesAnyNamed(k Kind, project uuid.UUID) bool { return len(p.named(k, project)) > 0 }

// CanKMS reports whether action is allowed on the named key of the project.
func (p *Paths) CanKMS(project uuid.UUID, key string, action Action) bool {
	return p.CanNamed(KindKMS, project, key, action)
}

// CanKMSAll reports whether action is allowed on every key of the project.
func (p *Paths) CanKMSAll(project uuid.UUID, action Action) bool {
	return p.CanAllNamed(KindKMS, project, action)
}

// SeesKMSKey reports whether any KMS policy names the key.
func (p *Paths) SeesKMSKey(project uuid.UUID, key string) bool {
	return p.SeesNamed(KindKMS, project, key)
}

// SeesKMS reports whether any KMS policy names the project.
func (p *Paths) SeesKMS(project uuid.UUID) bool { return p.SeesAnyNamed(KindKMS, project) }
