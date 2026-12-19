// Package search serves the search box of the console's top bar: projects,
// environments, folders, key names, certificates and KMS keys whose names
// contain the text, limited to what the caller may see. Values are never
// searched.
package search

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/kms"
	"github.com/FooFishes/EnvArk/internal/pki"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/secrets"
)

// PerKind is how many results of each kind come back at most.
const PerKind = 8

// Service implements the endpoint.
type Service struct {
	DB     *db.DB
	Access *policy.Loader
}

// Register adds the operation to api.
func Register(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "search", Method: http.MethodGet, Path: "/orgs/{org}/search",
		Summary:     "Find projects, environments, folders, keys, certificates and KMS keys by name",
		Description: "Matches names that contain the text, ignoring case, and returns only what the caller may see. Values are not searched.",
		Tags:        []string{"search"}, Security: httpapi.SessionAuth,
	}, s.search)
}

// SearchInput carries the text.
type SearchInput struct {
	Org string `path:"org" doc:"Organization slug"`
	Q   string `query:"q" maxLength:"100" doc:"Text the names contain"`
}

// SearchResult is one match. Project is empty for a project itself; Environment is
// set for environments, folders and keys; Folder for folders and keys.
type SearchResult struct {
	Kind        string `json:"kind" enum:"project,environment,folder,secret,certificate,kms_key"`
	Name        string `json:"name" doc:"The matched name: a project, environment, the last part of a folder path, a key, a certificate or a KMS key"`
	Project     string `json:"project"`
	DisplayName string `json:"display_name,omitempty" doc:"For a project, what people call it, if it has a name of its own"`
	Environment string `json:"environment,omitempty"`
	Folder      string `json:"folder,omitempty" doc:"Folder path; for a folder, its own path"`
	ID          string `json:"id,omitempty" doc:"Key or certificate id"`
}

// SearchOutput carries the matches, grouped by kind in the order of SearchResult.Kind.
type SearchOutput struct {
	Body struct {
		Results []SearchResult `json:"results"`
	}
}

func (s *Service) search(ctx context.Context, in *SearchInput) (*SearchOutput, error) {
	acc, err := s.Access.ForOrg(ctx, in.Org)
	if err != nil {
		return nil, err
	}
	out := &SearchOutput{}
	out.Body.Results = []SearchResult{}
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return out, nil
	}
	org, paths := acc.Org.ID, acc.Paths
	add := func(n *int, r SearchResult) bool {
		if *n >= PerKind {
			return false
		}
		*n++
		out.Body.Results = append(out.Body.Results, r)
		return true
	}

	projects, err := s.DB.SearchProjects(ctx, gen.SearchProjectsParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n := 0
	for _, p := range projects {
		if secrets.CanSeeProject(acc, p.ID) && !add(&n, SearchResult{Kind: "project", Name: p.Name, DisplayName: p.DisplayName}) {
			break
		}
	}

	envs, err := s.DB.SearchEnvironments(ctx, gen.SearchEnvironmentsParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n = 0
	for _, e := range envs {
		if secrets.CanSeeEnv(acc, e.ProjectID, e.Name) && !add(&n, SearchResult{Kind: "environment", Name: e.Name, Project: e.ProjectName, Environment: e.Name}) {
			break
		}
	}

	folders, err := s.DB.SearchFolders(ctx, gen.SearchFoldersParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n = 0
	for _, f := range folders {
		if !paths.SeesFolder(f.ProjectID, f.EnvironmentName, f.Path) {
			continue
		}
		name := f.Path[strings.LastIndexByte(f.Path, '/')+1:]
		if !add(&n, SearchResult{Kind: "folder", Name: name, Project: f.ProjectName, Environment: f.EnvironmentName, Folder: f.Path}) {
			break
		}
	}

	keys, err := s.DB.SearchSecrets(ctx, gen.SearchSecretsParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n = 0
	for _, k := range keys {
		if !paths.Can(k.ProjectID, k.EnvironmentName, k.FolderPath, k.Key, policy.ActionList) {
			continue
		}
		if !add(&n, SearchResult{Kind: "secret", Name: k.Key, Project: k.ProjectName, Environment: k.EnvironmentName, Folder: k.FolderPath, ID: k.ID.String()}) {
			break
		}
	}

	certs, err := s.DB.SearchCertificates(ctx, gen.SearchCertificatesParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n = 0
	for _, c := range certs {
		if pki.Sees(acc, c.ProjectID, c.Name) && !add(&n, SearchResult{Kind: "certificate", Name: c.Name, Project: c.ProjectName, ID: c.ID.String()}) {
			break
		}
	}

	kmsKeys, err := s.DB.SearchKMSKeys(ctx, gen.SearchKMSKeysParams{OrgID: org, Q: q})
	if err != nil {
		return nil, apierr.Internal(err)
	}
	n = 0
	for _, k := range kmsKeys {
		if kms.Visible(acc, k.ProjectID, k.Name) && !add(&n, SearchResult{Kind: "kms_key", Name: k.Name, Project: k.ProjectName}) {
			break
		}
	}
	return out, nil
}
