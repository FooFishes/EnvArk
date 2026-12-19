package secrets

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/identity"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/version"
)

// EnvironmentSummary is an environment as shown in lists and tabs.
type EnvironmentSummary struct {
	Name      string `json:"name"`
	Color     string `json:"color" enum:"celadon,mist,gamboge,clay,graphite,indigo"`
	Protected bool   `json:"protected"`
	KeyCount  int    `json:"key_count"`
}

// ProjectSummary is one row of the project list.
type ProjectSummary struct {
	ID            string               `json:"id" format:"uuid"`
	Name          string               `json:"name" doc:"The identifier, used in paths, references and the command line"`
	DisplayName   string               `json:"display_name" doc:"What people call the project; empty when it has none"`
	Description   string               `json:"description"`
	Environments  []EnvironmentSummary `json:"environments"`
	KeyCount      int                  `json:"key_count" doc:"Keys across every environment"`
	LastChange    *Stamp               `json:"last_change,omitempty"`
	ReferrerCount int                  `json:"referrer_count" doc:"Other projects that reference keys of this project"`
	KMS           bool                 `json:"kms" doc:"The caller sees KMS keys of the project or may create some"`
	CreateKMSKey  bool                 `json:"create_kms_key"`
	// Certificates is true when the caller sees certificates of the project
	// or may upload some.
	Certificates      bool `json:"certificates"`
	UploadCertificate bool `json:"upload_certificate"`
	// Databases is true when the caller sees database connections of the
	// project or may add some.
	Databases   bool `json:"databases"`
	AddDatabase bool `json:"add_database"`
}

// ProjectList is the project list.
type ProjectList struct {
	Body struct {
		Projects  []ProjectSummary `json:"projects"`
		CanCreate bool             `json:"can_create"`
	}
}

func (s *Service) listProjects(ctx context.Context, in *OrgParam) (*ProjectList, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	projects, err := s.DB.ListProjects(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	envs, err := s.DB.ListEnvironmentsByOrg(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	last, err := s.DB.ListProjectLastChanges(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	refs, err := s.DB.ListProjectReferrerCounts(ctx, acc.Org.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	byProject := map[uuid.UUID][]gen.ListEnvironmentsByOrgRow{}
	for _, e := range envs {
		byProject[e.ProjectID] = append(byProject[e.ProjectID], e)
	}
	lastBy := map[uuid.UUID]gen.ListProjectLastChangesRow{}
	for _, l := range last {
		lastBy[l.ProjectID] = l
	}
	refBy := map[uuid.UUID]int{}
	for _, r := range refs {
		refBy[r.ProjectID] = int(r.Referrers)
	}
	out := &ProjectList{}
	out.Body.Projects = []ProjectSummary{}
	out.Body.CanCreate = canManageProjects(acc)
	for _, p := range projects {
		if !canSeeProject(acc, p.ID) {
			continue
		}
		sum := ProjectSummary{ID: p.ID.String(), Name: p.Name, DisplayName: p.DisplayName, Description: p.Description, Environments: []EnvironmentSummary{}, ReferrerCount: refBy[p.ID],
			KMS: seesKMS(acc, p.ID), CreateKMSKey: canCreateKMSKey(acc, p.ID),
			Certificates: seesCerts(acc, p.ID), UploadCertificate: canUploadCert(acc, p.ID),
			Databases: seesDatabases(acc, p.ID), AddDatabase: canAddDatabase(acc, p.ID)}
		for _, e := range byProject[p.ID] {
			if !canSeeEnv(acc, p.ID, e.Name) {
				continue
			}
			n, err := s.listableCount(ctx, acc, p.ID, e.ID, e.Name, e.KeyCount)
			if err != nil {
				return nil, apierr.Internal(err)
			}
			sum.Environments = append(sum.Environments, EnvironmentSummary{Name: e.Name, Color: e.Color, Protected: e.Protected, KeyCount: n})
			sum.KeyCount += n
		}
		if l, ok := lastBy[p.ID]; ok {
			sum.LastChange = &Stamp{At: l.CreatedAt, By: l.ActorName}
		}
		out.Body.Projects = append(out.Body.Projects, sum)
	}
	return out, nil
}

// NewEnvironment describes an environment to create.
type NewEnvironment struct {
	Name  string `json:"name" minLength:"1" maxLength:"63"`
	Color string `json:"color" enum:"celadon,mist,gamboge,clay,graphite,indigo"`
}

// CreateProjectInput creates a project.
type CreateProjectInput struct {
	OrgParam
	Body struct {
		Name         string           `json:"name" minLength:"1" maxLength:"63" doc:"The identifier: lowercase letters, digits and hyphens"`
		DisplayName  string           `json:"display_name,omitempty" maxLength:"64" doc:"What people call the project, in any characters"`
		Description  string           `json:"description,omitempty" maxLength:"500"`
		Environments []NewEnvironment `json:"environments" maxItems:"20"`
	}
}

// ProjectOutput returns one project.
type ProjectOutput struct {
	Body Project
}

// Project is a project with its environments and what the caller may do.
type Project struct {
	ID           string               `json:"id" format:"uuid"`
	Name         string               `json:"name" doc:"The identifier, used in paths, references and the command line"`
	DisplayName  string               `json:"display_name" doc:"What people call the project; empty when it has none"`
	Description  string               `json:"description"`
	CreatedAt    time.Time            `json:"created_at"`
	Environments []EnvironmentSummary `json:"environments"`
	Can          ProjectCan           `json:"can"`
	version.Field
}

// projectVersion covers what updateProject changes.
func projectVersion(p gen.Project) string { return version.Of(p.DisplayName, p.Description) }

// ProjectCan lists what the caller may do with the project.
type ProjectCan struct {
	Update             bool `json:"update"`
	Delete             bool `json:"delete"`
	ManageEnvironments bool `json:"manage_environments" doc:"Create and delete environments"`
}

func (s *Service) createProject(ctx context.Context, in *CreateProjectInput) (*ProjectOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	if !canManageProjects(acc) {
		return nil, apierr.Forbidden()
	}
	name := strings.TrimSpace(in.Body.Name)
	var fields []apierr.FieldError
	if !policy.ValidName(name) {
		fields = append(fields, apierr.Field("body.name", "invalid_name", "lowercase letters, digits and hyphens"))
	}
	seen := map[string]bool{}
	for i, e := range in.Body.Environments {
		loc := "body.environments[" + strconv.Itoa(i) + "].name"
		switch {
		case !policy.ValidName(e.Name):
			fields = append(fields, apierr.Field(loc, "invalid_name", "lowercase letters, digits and hyphens"))
		case seen[e.Name]:
			fields = append(fields, apierr.Field(loc, apierr.CodeNameTaken, "duplicate environment"))
		}
		seen[e.Name] = true
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	projectID := uuid.NewV7()
	creator := acc.Principal.UserID
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// The project key is wrapped under the root key the instance uses,
		// and a rotation waits until the project is stored.
		if err := instance.LockRootKey(ctx, q, s.Keys); err != nil {
			return err
		}
		wrapped, err := s.Keys.WrapProjectKey(projectID, crypto.NewKey())
		if err != nil {
			return err
		}
		if err := q.CreateProject(ctx, gen.CreateProjectParams{
			ID: projectID, OrgID: acc.Org.ID, Name: name, DisplayName: strings.TrimSpace(in.Body.DisplayName), Description: strings.TrimSpace(in.Body.Description), MasterKey: wrapped, CreatedBy: &creator,
		}); err != nil {
			return err
		}
		for i, e := range in.Body.Environments {
			if err := createEnvironmentRows(ctx, q, projectID, e, int32(i)); err != nil {
				return err
			}
		}
		// The creator can work with every key of the new project.
		acts := make([]string, len(policy.AllActions))
		for i, a := range policy.AllActions {
			acts[i] = string(a)
		}
		if err := q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
			ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: projectID, SubjectType: "user", SubjectID: creator,
			Scope: "*:/*", Actions: acts, CreatedBy: &creator,
		}); err != nil {
			return err
		}
		// And every KMS key, certificate, issuing template and database connection of it.
		for _, kind := range []policy.Kind{policy.KindKMS, policy.KindCert, policy.KindTemplate, policy.KindDB} {
			named := make([]string, len(policy.Actions[kind]))
			for i, a := range policy.Actions[kind] {
				named[i] = string(a)
			}
			if err := q.CreatePathPolicy(ctx, gen.CreatePathPolicyParams{
				ID: uuid.NewV7(), OrgID: acc.Org.ID, ProjectID: projectID, SubjectType: "user", SubjectID: creator,
				Scope: policy.ResourceScope(kind, "*"), Actions: named, CreatedBy: &creator,
			}); err != nil {
				return err
			}
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &acc.Org.ID, Action: audit.ActionProjectCreate, ResourceType: "project", Resource: name})
	})
	if db.IsUniqueViolation(err, "") {
		return nil, apierr.Conflict(apierr.CodeNameTaken, "project name taken", apierr.Field("body.name", apierr.CodeNameTaken, "project name taken"))
	}
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return s.projectOutput(ctx, in.Org, name)
}

func createEnvironmentRows(ctx context.Context, q *gen.Queries, projectID uuid.UUID, e NewEnvironment, position int32) error {
	envID := uuid.NewV7()
	color := e.Color
	if !slices.Contains(Colors, color) {
		color = Colors[int(position)%len(Colors)]
	}
	if err := q.CreateEnvironment(ctx, gen.CreateEnvironmentParams{ID: envID, ProjectID: projectID, Name: e.Name, Color: color, Position: position}); err != nil {
		return err
	}
	_, err := q.EnsureFolder(ctx, gen.EnsureFolderParams{ID: uuid.NewV7(), EnvironmentID: envID, Path: "/"})
	return err
}

func (s *Service) projectOutput(ctx context.Context, org, name string) (*ProjectOutput, error) {
	sc, err := s.loadProject(ctx, ProjectParams{OrgParam: OrgParam{Org: org}, Project: name})
	if err != nil {
		return nil, err
	}
	envs, err := s.DB.ListEnvironments(ctx, sc.project.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ProjectOutput{Body: Project{
		ID: sc.project.ID.String(), Name: sc.project.Name, DisplayName: sc.project.DisplayName, Description: sc.project.Description, CreatedAt: sc.project.CreatedAt,
		Environments: []EnvironmentSummary{}, Field: version.Field{Version: projectVersion(sc.project)},
		Can: ProjectCan{
			Update:             canManageProjects(sc.acc),
			Delete:             canManageProjects(sc.acc),
			ManageEnvironments: canManageEnvironments(sc.acc, sc.project.ID),
		},
	}}
	for _, e := range envs {
		if !canSeeEnv(sc.acc, sc.project.ID, e.Name) {
			continue
		}
		n, err := s.listableCount(ctx, sc.acc, sc.project.ID, e.ID, e.Name, e.KeyCount)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		out.Body.Environments = append(out.Body.Environments, EnvironmentSummary{Name: e.Name, Color: e.Color, Protected: e.Protected, KeyCount: n})
	}
	return out, nil
}

func (s *Service) getProject(ctx context.Context, in *ProjectParams) (*ProjectOutput, error) {
	return s.projectOutput(ctx, in.Org, in.Project)
}

// UpdateProjectInput changes project details.
type UpdateProjectInput struct {
	ProjectParams
	Body struct {
		DisplayName *string `json:"display_name,omitempty" maxLength:"64" doc:"Empty removes it: the project is then shown by its name"`
		Description *string `json:"description,omitempty" maxLength:"500"`
		version.Given
	}
}

func (s *Service) updateProject(ctx context.Context, in *UpdateProjectInput) (*ProjectOutput, error) {
	sc, err := s.loadProject(ctx, in.ProjectParams)
	if err != nil {
		return nil, err
	}
	if !canManageProjects(sc.acc) {
		return nil, apierr.Forbidden()
	}
	if err := version.Check(in.Body.Version, projectVersion(sc.project)); err != nil {
		return nil, err
	}
	if in.Body.DisplayName != nil || in.Body.Description != nil {
		err := s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
			if in.Body.DisplayName != nil {
				if err := q.UpdateProjectDisplayName(ctx, gen.UpdateProjectDisplayNameParams{ID: sc.project.ID, DisplayName: strings.TrimSpace(*in.Body.DisplayName)}); err != nil {
					return err
				}
			}
			if in.Body.Description != nil {
				if err := q.UpdateProjectDescription(ctx, gen.UpdateProjectDescriptionParams{ID: sc.project.ID, Description: strings.TrimSpace(*in.Body.Description)}); err != nil {
					return err
				}
			}
			return audit.Record(ctx, q, audit.Event{OrgID: &sc.acc.Org.ID, Action: audit.ActionProjectUpdate, ResourceType: "project", Resource: sc.project.Name})
		})
		if err != nil {
			return nil, apierr.Internal(err)
		}
	}
	return s.projectOutput(ctx, in.Org, in.Project)
}

func (s *Service) deleteProject(ctx context.Context, in *ProjectParams) (*struct{}, error) {
	sc, err := s.loadProject(ctx, *in)
	if err != nil {
		return nil, err
	}
	if !canManageProjects(sc.acc) {
		return nil, apierr.Forbidden()
	}
	if n, err := s.DB.CountProtectedEnvironments(ctx, sc.project.ID); err != nil {
		return nil, apierr.Internal(err)
	} else if n > 0 {
		return nil, apierr.Conflict(CodeProtected, "turn approval protection off for every environment before deleting the project")
	}
	if err := identity.RequireRecentAuth(ctx); err != nil {
		return nil, err
	}
	if err := s.refuseBoundTargets(ctx, sc.project.ID, nil); err != nil {
		return nil, err
	}
	if err := s.refuseDatabases(ctx, sc.project.ID); err != nil {
		return nil, err
	}
	var envs []string
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		rows, err := q.ListEnvironments(ctx, sc.project.ID)
		if err != nil {
			return err
		}
		for _, e := range rows {
			envs = append(envs, e.Name)
		}
		if err := q.DeleteProject(ctx, sc.project.ID); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{OrgID: &sc.acc.Org.ID, Action: audit.ActionProjectDelete, ResourceType: "project", Resource: sc.project.Name})
	})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.notifyDeleted(ctx, sc, envs...)
	return nil, nil
}

// CompareOutput lists key names per environment.
type CompareOutput struct {
	Body struct {
		Environments []EnvironmentSummary `json:"environments"`
		Rows         []CompareRow         `json:"rows"`
	}
}

// CompareRow is one key name and the environments that have it.
type CompareRow struct {
	Folder  string   `json:"folder"`
	Key     string   `json:"key"`
	Present []string `json:"present" doc:"Environments that contain this key"`
}

func (s *Service) compare(ctx context.Context, in *ProjectParams) (*CompareOutput, error) {
	sc, err := s.loadProject(ctx, *in)
	if err != nil {
		return nil, err
	}
	envs, err := s.DB.ListEnvironments(ctx, sc.project.ID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	out := &CompareOutput{}
	out.Body.Environments = []EnvironmentSummary{}
	type rowKey struct{ folder, key string }
	rows := map[rowKey][]string{}
	for _, e := range envs {
		if !canSeeEnv(sc.acc, sc.project.ID, e.Name) {
			continue
		}
		keys, err := s.DB.ListLiveSecrets(ctx, e.ID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		n := 0
		for _, k := range keys {
			if !sc.acc.Paths.Can(sc.project.ID, e.Name, k.FolderPath, k.Key, policy.ActionList) {
				continue
			}
			n++
			rk := rowKey{k.FolderPath, k.Key}
			rows[rk] = append(rows[rk], e.Name)
		}
		out.Body.Environments = append(out.Body.Environments, EnvironmentSummary{Name: e.Name, Color: e.Color, Protected: e.Protected, KeyCount: n})
	}
	out.Body.Rows = make([]CompareRow, 0, len(rows))
	for rk, present := range rows {
		out.Body.Rows = append(out.Body.Rows, CompareRow{Folder: rk.folder, Key: rk.key, Present: present})
	}
	slices.SortFunc(out.Body.Rows, func(a, b CompareRow) int {
		if c := strings.Compare(a.Folder, b.Folder); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out, nil
}
