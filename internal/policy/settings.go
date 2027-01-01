// Package policy decides what a user may see and change.
//
// Two independent systems apply:
//   - Roles grant view or edit on settings groups and items (what the Web
//     console shows in its menus and settings pages).
//   - Path policies grant actions on keys inside projects (list, read, write,
//     delete, rollback), scoped by environment and folder.
package policy

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/FooFishes/EnvArk/internal/auth"
)

// Level is a permission level on a settings group or item.
type Level int

const (
	None Level = iota
	View
	Edit
)

func (l Level) String() string {
	switch l {
	case View:
		return "view"
	case Edit:
		return "edit"
	default:
		return "none"
	}
}

// ParseLevel accepts "view", "edit" or anything else as None.
func ParseLevel(s string) Level {
	switch s {
	case "view":
		return View
	case "edit":
		return Edit
	default:
		return None
	}
}

// Group is a settings group.
type Group string

const (
	GroupInstance     Group = "instance"
	GroupMembers      Group = "members"
	GroupSecrets      Group = "secrets"
	GroupCertificates Group = "certificates"
	GroupKMS          Group = "kms"
	GroupApprovals    Group = "approvals"
	GroupSync         Group = "sync"
	GroupAudit        Group = "audit"
)

// GroupItems lists every settings item, grouped. The order is the display order.
var GroupItems = map[Group][]string{
	GroupInstance:     {"root_key", "backup", "idp", "registration", "admins", "limits", "mail", "mcp", "github", "audit"},
	GroupMembers:      {"users", "groups", "roles", "machine", "policies", "jit"},
	GroupSecrets:      {"projects", "file_size_limit"},
	GroupCertificates: {"hosted", "expiry_reminders", "private_ca"},
	GroupKMS:          {"signing_keys"},
	GroupApprovals:    {"protection", "requests"},
	GroupSync:         {"targets", "databases", "gateways"},
	GroupAudit:        {"logs"},
}

// OrgGroups are the groups a role inside an organization can hold. The
// instance group belongs to instance administrators only.
var OrgGroups = []Group{GroupMembers, GroupSecrets, GroupCertificates, GroupKMS, GroupApprovals, GroupSync, GroupAudit}

// Builtin roles bound inside an organization.
const (
	RoleOrgAdmin = "org_admin"
	RoleAuditor  = "auditor"
)

// RolePermissions is the stored form of a custom role.
type RolePermissions struct {
	// Groups grants a level on a whole group, including items added later.
	Groups map[Group]string `json:"groups,omitempty"`
	// Items grants a level on single items, keyed "group.item".
	Items map[string]string `json:"items,omitempty"`
}

// Settings is the effective settings permission of one user in one organization.
type Settings struct {
	groups map[Group]Level
	items  map[string]Level
}

// NewSettings returns an empty permission set.
func NewSettings() *Settings {
	return &Settings{groups: map[Group]Level{}, items: map[string]Level{}}
}

func (s *Settings) grantGroup(g Group, l Level) {
	if l > s.groups[g] {
		s.groups[g] = l
	}
}

func (s *Settings) grantItem(key string, l Level) {
	if l > s.items[key] {
		s.items[key] = l
	}
}

// AddInstanceAdmin grants the instance group.
func (s *Settings) AddInstanceAdmin() { s.grantGroup(GroupInstance, Edit) }

// AddBuiltin applies a built-in organization role.
func (s *Settings) AddBuiltin(role string) {
	switch role {
	case RoleOrgAdmin:
		for _, g := range OrgGroups {
			s.grantGroup(g, Edit)
		}
	case RoleAuditor:
		for _, g := range OrgGroups {
			s.grantGroup(g, View)
		}
	}
}

// AddCustom applies a custom role. The instance group is ignored: custom
// roles cannot include it.
func (s *Settings) AddCustom(raw json.RawMessage) {
	var p RolePermissions
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return
	}
	for g, l := range p.Groups {
		if g == GroupInstance || !slices.Contains(OrgGroups, g) {
			continue
		}
		s.grantGroup(g, ParseLevel(l))
	}
	for key, l := range p.Items {
		g, _, ok := splitItem(key)
		if !ok || g == GroupInstance {
			continue
		}
		s.grantItem(key, ParseLevel(l))
	}
}

// Item returns the level on one item ("group.item").
func (s *Settings) Item(key string) Level {
	g, _, ok := splitItem(key)
	if !ok {
		return None
	}
	return max(s.groups[g], s.items[key])
}

// Group returns the highest level held on the group or any of its items.
func (s *Settings) Group(g Group) Level {
	l := s.groups[g]
	for _, item := range GroupItems[g] {
		l = max(l, s.items[string(g)+"."+item])
	}
	return l
}

// Can reports whether the level on item is at least want.
func (s *Settings) Can(item string, want Level) bool { return s.Item(item) >= want }

// agentItems are the settings items about things in a project. An agent has
// them in the projects of its authorization (Access.CanIn).
var agentItems = []string{"secrets.projects", "certificates.hosted", "kms.signing_keys", "sync.databases"}

// forAgent keeps of s what an agent may use on behalf of the user: what is
// about single projects, and the rest only when the user lets it manage the
// organization.
func (s *Settings) forAgent(a *auth.Agent) *Settings {
	out := NewSettings()
	limit := View
	if a.Write {
		limit = Edit
	}
	if a.Manage {
		for g, l := range s.groups {
			out.grantGroup(g, min(l, limit))
		}
		for item, l := range s.items {
			out.grantItem(item, min(l, limit))
		}
		return out
	}
	for _, item := range agentItems {
		out.grantItem(item, min(s.Item(item), limit))
	}
	return out
}

// Snapshot returns every item with a level above None, for the client.
func (s *Settings) Snapshot() map[string]string {
	out := map[string]string{}
	for _, g := range slices.Sorted(maps.Keys(GroupItems)) {
		for _, item := range GroupItems[g] {
			key := string(g) + "." + item
			if l := s.Item(key); l > None {
				out[key] = l.String()
			}
		}
	}
	return out
}

func splitItem(key string) (Group, string, bool) {
	for i := range len(key) {
		if key[i] == '.' {
			g := Group(key[:i])
			item := key[i+1:]
			if slices.Contains(GroupItems[g], item) {
				return g, item, true
			}
			return "", "", false
		}
	}
	return "", "", false
}
