package secrets

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// ReadValuesInput asks for the values of an environment or one of its folders.
type ReadValuesInput struct {
	EnvParams
	Body struct {
		Folder string   `json:"folder,omitempty" maxLength:"255" doc:"Folder to read, with its subfolders; omit for the whole environment"`
		Keys   []string `json:"keys,omitempty" maxItems:"100" doc:"Only these keys, in the folder and its subfolders; omit for every key. Only the values returned are recorded as read."`
	}
}

// Value is the value of one key.
type Value struct {
	Folder    string  `json:"folder"`
	Key       string  `json:"key"`
	Version   int     `json:"version"`
	ValueType string  `json:"value_type" enum:"text,multiline,file"`
	Value     *string `json:"value,omitempty" doc:"Text value"`
	File      []byte  `json:"file,omitempty" doc:"File content"`
	FileName  *string `json:"file_name,omitempty"`
	RefLabel  *string `json:"ref_label,omitempty" doc:"Set when the value was read through a reference"`
}

// UnreadableKey is a key the caller can list but whose value did not come back.
type UnreadableKey struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
	Reason string `json:"reason" doc:"forbidden without the read action; otherwise the error code of a broken reference, e.g. ref_invalid"`
}

// ReadValuesOutput carries the values.
type ReadValuesOutput struct {
	Body struct {
		Project     string          `json:"project"`
		Environment string          `json:"environment"`
		Folder      string          `json:"folder"`
		Values      []Value         `json:"values"`
		Unreadable  []UnreadableKey `json:"unreadable"`
	}
}

// readValues returns every value the caller may read under a folder in one
// request, for envark run and envarkd. Each value read is audited like a
// single read, and nothing is returned unless the records are written.
func (s *Service) readValues(ctx context.Context, in *ReadValuesInput) (*ReadValuesOutput, error) {
	sc, err := s.loadEnv(ctx, in.EnvParams)
	if err != nil {
		return nil, err
	}
	folder := in.Body.Folder
	if folder == "" {
		folder = "/"
	}
	if !policy.ValidFolderPath(folder) {
		return nil, apierr.Invalid(apierr.Field("body.folder", apierr.CodeFolderNotFound, "folder not found"))
	}
	var rows []secretRow
	if folder == "/" {
		keys, err := s.DB.ListLiveSecrets(ctx, sc.env.ID)
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for _, k := range keys {
			rows = append(rows, secretRow(k))
		}
	} else {
		keys, err := s.DB.ListLiveSecretsUnder(ctx, gen.ListLiveSecretsUnderParams{EnvironmentID: sc.env.ID, Path: folder})
		if err != nil {
			return nil, apierr.Internal(err)
		}
		for _, k := range keys {
			rows = append(rows, secretRow(k))
		}
	}
	pk, err := s.projectKey(sc.project)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	paths, proj, env := sc.acc.Paths, sc.project.ID, sc.env.Name
	out := &ReadValuesOutput{}
	out.Body.Project, out.Body.Environment, out.Body.Folder = sc.project.Name, sc.env.Name, folder
	out.Body.Values, out.Body.Unreadable = []Value{}, []UnreadableKey{}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		for _, r := range rows {
			if len(in.Body.Keys) > 0 && !slices.Contains(in.Body.Keys, r.Key) {
				continue
			}
			if !paths.Can(proj, env, r.FolderPath, r.Key, policy.ActionList) {
				continue
			}
			// A key a single-use grant was used on is no longer readable.
			if !paths.UseKey(proj, env, r.FolderPath, r.Key, policy.ActionRead) {
				out.Body.Unreadable = append(out.Body.Unreadable, UnreadableKey{Folder: r.FolderPath, Key: r.Key, Reason: apierr.CodeForbidden})
				continue
			}
			var val plainValue
			var err error
			if r.RefLabel != nil {
				val, err = s.readSource(ctx, q, sc.acc.Org.ID, r.RefSecretID)
			} else {
				val, err = decryptWith(ctx, q, pk, r.ID, r.Version)
			}
			var prob *apierr.Problem
			if errors.As(err, &prob) {
				out.Body.Unreadable = append(out.Body.Unreadable, UnreadableKey{Folder: r.FolderPath, Key: r.Key, Reason: prob.Code})
				continue
			}
			if err != nil {
				return err
			}
			if err := audit.Record(ctx, q, audit.Event{
				OrgID: &sc.acc.Org.ID, Action: audit.ActionSecretRead, ResourceType: "secret",
				Resource: resourceName(sc.project.Name, sc.env.Name, r.FolderPath, r.Key),
				Detail:   map[string]any{"version": r.Version, "purpose": "export"},
			}); err != nil {
				return err
			}
			v := Value{Folder: r.FolderPath, Key: r.Key, Version: int(r.Version), ValueType: val.valueType, FileName: val.fileName, RefLabel: r.RefLabel}
			if val.valueType == TypeFile {
				v.File = val.plain
			} else {
				v.Value = ptr(string(val.plain))
			}
			out.Body.Values = append(out.Body.Values, v)
		}
		return sc.acc.Claim(ctx, q)
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	return out, nil
}
