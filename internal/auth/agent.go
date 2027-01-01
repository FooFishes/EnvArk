package auth

import (
	"slices"
	"uuid"
)

// Prefixes of the tokens an agent holds after a user authorized it over
// OAuth. They open the MCP endpoint only, never the REST API.
const (
	AgentAccessPrefix  = "eva_"
	AgentRefreshPrefix = "evr_"
)

// Agent is the authorization a user gave an agent, such as Claude, that a
// call over MCP came with. It narrows what the user may do and adds nothing.
// All methods take nil as "no agent": a call the user makes themselves is
// not narrowed.
type Agent struct {
	GrantID uuid.UUID
	// Name is the agent as the user saw it when authorizing.
	Name  string
	OrgID uuid.UUID
	Write bool
	// Manage includes the organization itself (members, permissions, audit,
	// settings) and, for an instance administrator, the instance. Only with
	// AllProjects.
	Manage bool
	// AllProjects stands for every project of the organization and every
	// environment in them, later ones included; Projects is empty then.
	AllProjects bool
	// Projects maps each project to its environments; nil stands for every
	// environment, later ones included.
	Projects map[uuid.UUID][]string
}

// AllowsProject reports whether the project is part of the authorization.
func (a *Agent) AllowsProject(project uuid.UUID) bool {
	if a == nil {
		return true
	}
	_, ok := a.Projects[project]
	return ok || a.AllProjects
}

// AllowsEnv reports whether the environment is part of the authorization.
func (a *Agent) AllowsEnv(project uuid.UUID, env string) bool {
	if a == nil {
		return true
	}
	if a.AllProjects {
		return true
	}
	envs, ok := a.Projects[project]
	return ok && (envs == nil || slices.Contains(envs, env))
}

// AllowsAllEnvs reports whether every environment of the project is part of
// the authorization, also ones created later.
func (a *Agent) AllowsAllEnvs(project uuid.UUID) bool {
	if a == nil {
		return true
	}
	envs, ok := a.Projects[project]
	return a.AllProjects || ok && envs == nil
}

// CanWrite reports whether the authorization includes changing anything.
func (a *Agent) CanWrite() bool { return a == nil || a.Write }
