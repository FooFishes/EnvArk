package secrets

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/policy"
)

// ShareTTL is how long a one-time share link stays valid when nobody opens it.
const ShareTTL = 24 * time.Hour

// A share link lives only in Redis, keyed by the hash of its token: opening it
// takes the entry away, so a link opens once, and Redis forgets it after
// ShareTTL. The entry names the key and the version; the value itself is
// decrypted when the link is opened and never leaves PostgreSQL encrypted.
func shareKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "envark:share:" + hex.EncodeToString(sum[:])
}

type shareEntry struct {
	Org      uuid.UUID `json:"org"`
	Secret   uuid.UUID `json:"secret"`
	Version  int32     `json:"version"`
	SharedBy string    `json:"shared_by"`
	Expires  time.Time `json:"expires"`
	// Source pins the version of a reference's source when the link was
	// made: the recipient sees that value, not a later one.
	Source *shareSource `json:"source,omitempty"`
}

type shareSource struct {
	Project uuid.UUID `json:"project"`
	Secret  uuid.UUID `json:"secret"`
	Version int32     `json:"version"`
}

func registerShare(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "shareSecret", Method: http.MethodPost, Path: "/orgs/{org}/secrets/{secret}/share",
		Summary:     "Make a one-time link to the current value of a key",
		Description: "Needs the read action on the key. The link opens once, and stops working 24 hours after it was made when nobody opened it.",
		Tags:        []string{"secrets"}, Security: httpapi.SessionAuth, DefaultStatus: http.StatusCreated,
	}, s.share)
	huma.Register(api.V1, huma.Operation{
		OperationID: "openShare", Method: http.MethodPost, Path: "/shares/{token}",
		Summary:     "Open a one-time share link",
		Description: "Needs no session. The link stops working as it is opened; a link opened before, or older than 24 hours, is not found.",
		Tags:        []string{"secrets"},
	}, s.openShare)
}

// ShareInput names the key to share.
type ShareInput struct {
	SecretParams
}

// ShareOutput carries the new link.
type ShareOutput struct {
	Body struct {
		Token     string    `json:"token" doc:"Goes into the console address /share/{token}"`
		ExpiresAt time.Time `json:"expires_at"`
	}
}

func (s *Service) share(ctx context.Context, in *ShareInput) (*ShareOutput, error) {
	if s.Redis == nil {
		return nil, apierr.Internal(errors.New("share links need Redis"))
	}
	sc, row, err := s.loadSecret(ctx, in.SecretParams)
	if err != nil {
		return nil, err
	}
	if !sc.acc.Paths.UseKey(sc.project.ID, sc.env.Name, row.FolderPath, row.Key, policy.ActionRead) {
		return nil, apierr.Forbidden()
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, apierr.Internal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(ShareTTL).UTC().Truncate(time.Second)
	entry := shareEntry{Org: sc.acc.Org.ID, Secret: row.ID, Version: row.Version, Expires: expires}
	if row.RefLabel != nil {
		src, err := sourceVersion(ctx, s.DB.Queries, sc.acc.Org.ID, row.RefSecretID)
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return nil, prob
		}
		if err != nil {
			return nil, apierr.Internal(err)
		}
		entry.Source = &shareSource{Project: src.project, Secret: src.secret, Version: src.version}
	}
	if p := auth.FromContext(ctx); p != nil {
		entry.SharedBy = p.Name()
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	resource := resourceName(sc.project.Name, sc.env.Name, row.FolderPath, row.Key)
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		// Sharing hands the value on, so it counts as reading it.
		if err := sc.acc.Claim(ctx, q); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &sc.acc.Org.ID, Action: audit.ActionSecretShare, ResourceType: "secret", Resource: resource,
			Detail: map[string]any{"version": row.Version, "expires_at": expires},
		})
	})
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, prob
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if err := s.Redis.Set(ctx, shareKey(token), b, ShareTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	out := &ShareOutput{}
	out.Body.Token, out.Body.ExpiresAt = token, expires
	return out, nil
}

// OpenShareInput carries the token of a link.
type OpenShareInput struct {
	Token string `path:"token" maxLength:"100"`
}

// OpenShareOutput carries the shared value.
type OpenShareOutput struct {
	Body struct {
		Key       string    `json:"key"`
		ValueType string    `json:"value_type" enum:"text,multiline,file"`
		Value     *string   `json:"value,omitempty" doc:"Text value"`
		File      []byte    `json:"file,omitempty" doc:"File content"`
		FileName  *string   `json:"file_name,omitempty"`
		SharedBy  string    `json:"shared_by"`
		ExpiresAt time.Time `json:"expires_at"`
	}
}

func (s *Service) openShare(ctx context.Context, in *OpenShareInput) (*OpenShareOutput, error) {
	if s.Redis == nil {
		return nil, apierr.Internal(errors.New("share links need Redis"))
	}
	gone := apierr.NotFound("share link")
	b, err := s.Redis.GetDel(ctx, shareKey(in.Token)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, gone
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var e shareEntry
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, apierr.Internal(err)
	}
	loc, err := s.DB.ResolveSecretLocation(ctx, e.Secret)
	if db.IsNotFound(err) || (err == nil && (loc.OrgID != e.Org || loc.DeletedAt != nil)) {
		// The key was deleted since the link was made.
		return nil, gone
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	v, err := s.DB.GetSecretVersion(ctx, gen.GetSecretVersionParams{SecretID: e.Secret, Version: e.Version})
	if db.IsNotFound(err) || (err == nil && v.Op == "delete") {
		return nil, gone
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	var val plainValue
	switch {
	case e.Source != nil:
		// The source as it was when the link was made; a deleted source
		// ends the link like a deleted key does.
		var src gen.ResolveSecretLocationRow
		src, err = s.DB.ResolveSecretLocation(ctx, e.Source.Secret)
		if db.IsNotFound(err) || (err == nil && (src.OrgID != e.Org || src.DeletedAt != nil)) {
			return nil, gone
		}
		if err == nil {
			val, err = s.decryptVersion(ctx, s.DB.Queries, e.Source.Project, e.Source.Secret, e.Source.Version)
			if db.IsNotFound(err) {
				return nil, gone
			}
		}
	case v.RefLabel != nil:
		val, err = s.readSource(ctx, s.DB.Queries, e.Org, v.RefSecretID)
	default:
		val, err = s.decryptVersion(ctx, s.DB.Queries, loc.ProjectID, e.Secret, e.Version)
	}
	var prob *apierr.Problem
	if errors.As(err, &prob) {
		return nil, gone
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	proj, err := s.DB.GetProjectByID(ctx, loc.ProjectID)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = audit.Record(ctx, s.DB.Queries, audit.Event{
		OrgID: &e.Org, Action: audit.ActionSecretShareOpen, ResourceType: "secret",
		Resource: resourceName(proj.Name, loc.EnvironmentName, loc.FolderPath, loc.Key),
		Detail:   map[string]any{"version": e.Version, "shared_by": e.SharedBy},
	})
	if err != nil {
		// A value is never returned without its audit record.
		return nil, apierr.Internal(err)
	}
	out := &OpenShareOutput{}
	out.Body.Key, out.Body.ValueType, out.Body.FileName = loc.Key, val.valueType, val.fileName
	out.Body.SharedBy, out.Body.ExpiresAt = e.SharedBy, e.Expires
	if val.valueType == TypeFile {
		out.Body.File = val.plain
	} else {
		out.Body.Value = ptr(string(val.plain))
	}
	return out, nil
}
