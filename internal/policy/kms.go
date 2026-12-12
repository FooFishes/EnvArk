package policy

import (
	"slices"
	"strings"
	"uuid"
)

// KMS actions a path policy grants on the KMS keys of its project.
const (
	// ActionSign signs digests and verifies signatures.
	ActionSign Action = "sign"
	// ActionCrypt encrypts and decrypts.
	ActionCrypt Action = "crypt"
	// ActionManage creates and deletes keys.
	ActionManage Action = "manage"
)

// KMSActions in display order.
var KMSActions = []Action{ActionSign, ActionCrypt, ActionManage}

// KMSPrefix starts the scope of a KMS policy: kms:* or kms:<key name>.
const KMSPrefix = "kms:"

// IsKMSScope reports whether s names KMS keys rather than secret paths. A
// secret scope always holds a path starting with "/", a KMS scope never.
func IsKMSScope(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, KMSPrefix) && !strings.Contains(s, "/")
}

// ParseKMSScope parses kms:* or kms:<key name> and returns "*" or the name.
func ParseKMSScope(s string) (string, bool) {
	name, ok := strings.CutPrefix(strings.TrimSpace(s), KMSPrefix)
	if !ok || (name != "*" && !validName(name)) {
		return "", false
	}
	return name, true
}

// KMSScope is the scope string of a key, or of every key for "*".
func KMSScope(name string) string { return KMSPrefix + name }

// kmsRule is a KMS policy: its key ("*" for all) and actions.
type kmsRule struct {
	key     string
	actions []Action
}

// CanKMS reports whether action is allowed on the named key of the project.
func (p *Paths) CanKMS(project uuid.UUID, key string, action Action) bool {
	for _, r := range p.kms[project] {
		if (r.key == "*" || r.key == key) && slices.Contains(r.actions, action) {
			return true
		}
	}
	return false
}

// CanKMSAll reports whether action is allowed on every key of the project,
// including keys created later; creating a key requires manage here.
func (p *Paths) CanKMSAll(project uuid.UUID, action Action) bool {
	for _, r := range p.kms[project] {
		if r.key == "*" && slices.Contains(r.actions, action) {
			return true
		}
	}
	return false
}

// SeesKMSKey reports whether any KMS policy names the key.
func (p *Paths) SeesKMSKey(project uuid.UUID, key string) bool {
	for _, r := range p.kms[project] {
		if r.key == "*" || r.key == key {
			return true
		}
	}
	return false
}

// SeesKMS reports whether any KMS policy names the project.
func (p *Paths) SeesKMS(project uuid.UUID) bool { return len(p.kms[project]) > 0 }
