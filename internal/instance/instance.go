// Package instance serves the instance status and the first-run setup that
// creates the instance administrator, the first organization and the
// recovery kit.
package instance

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/policy"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// Capabilities delivered in this release. The Web console hides the menus and
// pages of capabilities that are not listed.
var Capabilities = []string{"secrets", "secret_references", "audit", "org_settings", "members", "backup", "machine_identities", "certificates", "mail", "sso", "cli", "instance_audit", "sync", "kms", "approvals", "private_ca", "databases", "gateways", "jit", "root_key", "instance_admins", "instance_limits", "orgs", "registration", "mcp", "github_app"}

// Service implements the instance endpoints.
type Service struct {
	DB      *db.DB
	Keys    *seal.Keyring
	Redis   *redis.Client
	Log     *slog.Logger
	Version string
	// KeySource is where this server read the root key at start: env, file,
	// or none with manual unseal.
	KeySource string
	// DeployedKey is the root key the deployment sets, nil with manual unseal.
	DeployedKey *crypto.Key
	// CookieSecure marks the unseal page's cookie Secure.
	CookieSecure bool
	// PublicURL is the Web console address; registration needs it for its mails.
	PublicURL string

	unseal unsealProgress
}

const setupTTL = time.Hour

func setupKey(id string) string { return "envark:setup:" + id }

// Register adds the operations to api.
func Register(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "getMeta",
		Method:      http.MethodGet,
		Path:        "/meta",
		Summary:     "Instance status and capabilities",
		Tags:        []string{"instance"},
	}, s.meta)

	huma.Register(api.V1, huma.Operation{
		OperationID: "createRecoveryKit",
		Method:      http.MethodPost,
		Path:        "/setup/recovery-kit",
		Summary:     "Generate the recovery kit for a new instance",
		Description: "Generates the recovery code. The code is kept for one hour and used by completeSetup.",
		Tags:        []string{"instance"},
	}, s.recoveryKit)

	huma.Register(api.V1, huma.Operation{
		OperationID:   "completeSetup",
		Method:        http.MethodPost,
		Path:          "/setup",
		Summary:       "Initialize a new instance",
		Tags:          []string{"instance"},
		DefaultStatus: http.StatusNoContent,
	}, s.complete)
	registerCustody(api, s)
}

// MetaOutput describes the instance to clients before login.
type MetaOutput struct {
	Body struct {
		Version      string   `json:"version" doc:"Server version"`
		APIVersion   int      `json:"api_version" doc:"Version of the REST contract; the Web console refuses to work with a different one"`
		Initialized  bool     `json:"initialized" doc:"Whether first-run setup has completed"`
		Sealed       bool     `json:"sealed" doc:"Whether the root key is not loaded"`
		Capabilities []string `json:"capabilities" doc:"Capabilities delivered by this server"`
		// Registration is off unless an instance administrator opens it.
		Registration bool `json:"registration" doc:"Whether anyone may register an account; otherwise accounts come from invitations and administrators"`
		// MCP is off unless an instance administrator turns it on.
		MCP bool `json:"mcp" doc:"Whether users may authorize agents to work over MCP"`
	}
}

func (s *Service) meta(ctx context.Context, _ *struct{}) (*MetaOutput, error) {
	out := &MetaOutput{}
	out.Body.Version = s.Version
	out.Body.APIVersion = httpapi.APIVersion
	out.Body.Capabilities = Capabilities
	inst, err := s.DB.GetInstance(ctx)
	switch {
	case err == nil:
		out.Body.Initialized = true
		out.Body.Registration = s.PublicURL != "" && RegistrationOpen(inst.Settings)
		out.Body.MCP = s.PublicURL != "" && MCPOn(inst.Settings)
	case db.IsNotFound(err):
	default:
		return nil, apierr.Internal(err)
	}
	_, err = s.Keys.Root()
	out.Body.Sealed = err != nil
	return out, nil
}

// RecoveryKitOutput is the generated recovery kit.
type RecoveryKitOutput struct {
	Body struct {
		SetupID     string `json:"setup_id" doc:"Pass to completeSetup"`
		Fingerprint string `json:"fingerprint" doc:"Instance fingerprint, e.g. SHA256:9c41 7ad2 03fe 6b18"`
		FileName    string `json:"file_name"`
		Content     string `json:"content" doc:"Text of the recovery kit file"`
	}
}

func (s *Service) recoveryKit(ctx context.Context, _ *struct{}) (*RecoveryKitOutput, error) {
	if err := s.requireUninitialized(ctx); err != nil {
		return nil, err
	}
	root, err := s.Keys.Root()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	recovery := crypto.NewKey()
	id := uuid.NewV4().String()
	if err := s.Redis.Set(ctx, setupKey(id), recovery.Base64(), setupTTL).Err(); err != nil {
		return nil, apierr.Internal(err)
	}
	fp := crypto.Fingerprint(root)
	out := &RecoveryKitOutput{}
	out.Body.SetupID = id
	out.Body.Fingerprint = fp
	out.Body.FileName = "envark-recovery-kit.txt"
	out.Body.Content = RecoveryKitText(i18n.FromContext(ctx), fp, recovery, time.Now())
	return out, nil
}

// The lines of a recovery kit that are read back, in each language a kit
// may be written in.
var (
	KitFingerprintLabels = []string{"Instance fingerprint", "实例指纹"}
	KitCodeLabels        = []string{"Root key recovery code", "根密钥恢复码"}
)

// RecoveryKitText renders the recovery kit file in the language l. A kit
// restores an instance whatever its language.
func RecoveryKitText(l i18n.Lang, fingerprint string, recovery crypto.Key, at time.Time) string {
	code, time := FormatRecoveryCode(recovery), at.UTC().Format(time.RFC3339)
	return i18n.In(l, `EnvArk recovery kit

Instance fingerprint    `+fingerprint+`
Root key recovery code  `+code+`
Generated               `+time+`

To restore: on the setup page of a new instance, choose “Restore from a snapshot”,
then upload the snapshot and this file.
`, `EnvArk 急救恢复卡

实例指纹      `+fingerprint+`
根密钥恢复码  `+code+`
生成时间      `+time+`

在新实例的初始化页面选择「从快照恢复」时，上传快照包与本文件。
`)
}

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// FormatRecoveryCode renders a recovery key as groups of four characters.
func FormatRecoveryCode(k crypto.Key) string {
	s := recoveryEncoding.EncodeToString(k[:])
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i:min(i+4, len(s))])
	}
	return b.String()
}

// ParseRecoveryCode reverses FormatRecoveryCode.
func ParseRecoveryCode(code string) (crypto.Key, error) {
	clean := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(code)))
	b, err := recoveryEncoding.DecodeString(clean)
	if err != nil {
		return crypto.Key{}, fmt.Errorf("invalid recovery code: %w", err)
	}
	return crypto.KeyFromBytes(b)
}

// EscrowAAD binds the root key escrow to its purpose.
var EscrowAAD = []byte("envark/root-key-escrow/v1")

// SetupInput creates the instance.
type SetupInput struct {
	Body struct {
		SetupID string     `json:"setup_id" minLength:"1"`
		Admin   SetupAdmin `json:"admin"`
		OrgName string     `json:"org_name" minLength:"1" maxLength:"64"`
	}
}

// SetupAdmin is the first instance administrator.
type SetupAdmin struct {
	Username string `json:"username" minLength:"1" maxLength:"64"`
	Password string `json:"password" minLength:"1" maxLength:"256"`
	Email    string `json:"email,omitempty" maxLength:"254" doc:"Optional"`
}

func (s *Service) complete(ctx context.Context, in *SetupInput) (*struct{}, error) {
	if err := s.requireUninitialized(ctx); err != nil {
		return nil, err
	}
	var fields []apierr.FieldError
	username := strings.TrimSpace(in.Body.Admin.Username)
	if !ValidUsername(username) {
		fields = append(fields, apierr.Field("body.admin.username", "invalid_username", "letters, digits, '.', '_' and '-' only"))
	}
	if utf8.RuneCountInString(in.Body.Admin.Password) < auth.MinPasswordLength {
		fields = append(fields, apierr.Field("body.admin.password", "password_too_short", fmt.Sprintf("at least %d characters", auth.MinPasswordLength)))
	}
	var email *string
	if e := strings.TrimSpace(in.Body.Admin.Email); e != "" {
		if !ValidEmail(e) {
			fields = append(fields, apierr.Field("body.admin.email", "invalid_email", "not an email address"))
		}
		email = &e
	}
	orgName := strings.TrimSpace(in.Body.OrgName)
	if orgName == "" {
		fields = append(fields, apierr.Field("body.org_name", "required", "organization name is required"))
	}
	if len(fields) > 0 {
		return nil, apierr.Invalid(fields...)
	}
	encoded, err := s.Redis.Get(ctx, setupKey(in.Body.SetupID)).Result()
	if err == redis.Nil {
		return nil, apierr.Conflict(apierr.CodeSetupExpired, "recovery kit expired; generate a new one")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	recovery, err := crypto.ParseKey(encoded)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	root, err := s.Keys.Root()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	hash, err := auth.HashPassword(in.Body.Admin.Password)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	systemKey, err := s.Keys.WrapSystemKey(crypto.NewKey())
	if err != nil {
		return nil, apierr.Internal(err)
	}
	userID, orgID := uuid.NewV7(), uuid.NewV7()
	orgKey, err := s.Keys.WrapOrgKey(orgID, crypto.NewKey())
	if err != nil {
		return nil, apierr.Internal(err)
	}
	err = s.DB.Tx(ctx, func(q *gen.Queries, _ pgx.Tx) error {
		if err := q.CreateInstance(ctx, gen.CreateInstanceParams{
			Fingerprint:   crypto.Fingerprint(root),
			RootKeyCheck:  seal.CheckValue(root),
			RootKeyEscrow: crypto.Seal(recovery, root[:], EscrowAAD),
			SystemKey:     systemKey,
			Settings:      json.RawMessage(`{}`),
		}); err != nil {
			return err
		}
		if err := q.CreateUser(ctx, gen.CreateUserParams{
			ID: userID, Username: username, Email: email, DisplayName: username, PasswordHash: &hash, IsInstanceAdmin: true,
		}); err != nil {
			return err
		}
		if err := q.CreateOrg(ctx, gen.CreateOrgParams{
			ID: orgID, Slug: NewOrgSlug(), Name: orgName, MasterKey: orgKey, Settings: json.RawMessage(`{}`),
		}); err != nil {
			return err
		}
		if err := q.AddOrgMember(ctx, gen.AddOrgMemberParams{OrgID: orgID, UserID: userID}); err != nil {
			return err
		}
		role := policy.RoleOrgAdmin
		if err := q.CreateRoleBinding(ctx, gen.CreateRoleBindingParams{
			ID: uuid.NewV7(), OrgID: orgID, BuiltinRole: &role, SubjectType: "user", SubjectID: userID,
		}); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{
			OrgID: &orgID, Action: audit.ActionInstanceInit, ResourceType: "instance", Resource: orgName, ActorName: username,
		})
	})
	if db.IsUniqueViolation(err, "instance_pkey") {
		return nil, apierr.Conflict(apierr.CodeAlreadyInitialized, "instance already initialized")
	}
	if err != nil {
		return nil, apierr.Internal(err)
	}
	s.Redis.Del(ctx, setupKey(in.Body.SetupID))
	s.Log.InfoContext(ctx, "instance initialized", "admin", username)
	return nil, nil
}

func (s *Service) requireUninitialized(ctx context.Context) error {
	_, err := s.DB.GetInstance(ctx)
	if err == nil {
		return apierr.Conflict(apierr.CodeAlreadyInitialized, "instance already initialized")
	}
	if !db.IsNotFound(err) {
		return apierr.Internal(err)
	}
	return nil
}

// ValidUsername accepts 1–64 letters, digits, '.', '_' and '-'.
func ValidUsername(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// emailPattern is one name, one '@' and a domain of at least two labels. Names
// and domains may be in any script; quoted names and IP addresses in brackets
// are not taken. web/src/lib/email.ts checks the same.
var emailPattern = regexp.MustCompile(
	`^([\p{L}\p{M}\p{N}!#$%&'*+/=?^_{|}~\x60-]+(?:\.[\p{L}\p{M}\p{N}!#$%&'*+/=?^_{|}~\x60-]+)*)` +
		`@((?:[\p{L}\p{N}](?:[\p{L}\p{M}\p{N}-]*[\p{L}\p{M}\p{N}])?\.)+[\p{L}\p{N}](?:[\p{L}\p{M}\p{N}-]*[\p{L}\p{M}\p{N}])?)$`)

// ValidEmail tells whether s is an address a mail can be sent to, of at most
// 254 characters. Whether anyone reads it only a mail to it can tell.
func ValidEmail(s string) bool {
	if utf8.RuneCountInString(s) > 254 {
		return false
	}
	m := emailPattern.FindStringSubmatch(s)
	if m == nil || utf8.RuneCountInString(m[1]) > 64 {
		return false
	}
	labels := strings.Split(m[2], ".")
	for _, l := range labels {
		if utf8.RuneCountInString(l) > 63 {
			return false
		}
	}
	// 10.0.0.1 is an address, not a domain.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// RegistrationOpen reads from the instance settings whether anyone may
// register. Registering starts with a mail, so it is closed without a mail
// server whatever the setting says.
func RegistrationOpen(settings json.RawMessage) bool {
	var all struct {
		Registration struct {
			Open bool `json:"open"`
		} `json:"registration"`
		Mail json.RawMessage `json:"mail"`
	}
	if err := json.Unmarshal(settings, &all); err != nil {
		return false
	}
	return all.Registration.Open && len(all.Mail) > 0
}

// MCPOn reads from the instance settings whether agents may connect over MCP.
func MCPOn(settings json.RawMessage) bool {
	var all struct {
		MCP struct {
			Enabled bool `json:"enabled"`
		} `json:"mcp"`
	}
	return json.Unmarshal(settings, &all) == nil && all.MCP.Enabled
}

// LoginPolicy is which ways of logging in the instance allows, for every
// organization. Turning one off takes effect at the next login: sessions and
// what users have set up stay.
type LoginPolicy struct {
	Password bool `json:"password" doc:"Username or email with a password; instance administrators can always use theirs"`
	SSO      bool `json:"sso" doc:"The connected identity providers"`
	Passkey  bool `json:"passkey" doc:"A Passkey alone; as a second factor it always works"`
	// EmailLink additionally needs a mail server and a public address.
	EmailLink bool `json:"email_link" doc:"A link mailed to the user"`
	// AllowedDomains are the email domains whose owners get an account at
	// their first login through an identity provider. Empty: nobody.
	AllowedDomains []string `json:"allowed_domains" nullable:"false" doc:"Email domains whose owners get an account at their first login through an identity provider; empty for none"`
}

// LoginPolicyOf reads the login policy from the instance settings. A setting
// that is missing has its default; the database function can_log_in reads
// password and sso the same way.
func LoginPolicyOf(settings json.RawMessage) (LoginPolicy, error) {
	all := struct {
		Login LoginPolicy `json:"login"`
	}{LoginPolicy{Password: true, SSO: true, Passkey: true}}
	if err := json.Unmarshal(settings, &all); err != nil {
		return LoginPolicy{}, err
	}
	if all.Login.AllowedDomains == nil {
		all.Login.AllowedDomains = []string{}
	}
	return all.Login, nil
}

// MayCreateAccount reports whether the owner of a verified email gets an
// account at their first login. Subdomains do not count.
func (p LoginPolicy) MayCreateAccount(email string) bool {
	at := strings.LastIndexByte(email, '@')
	return at > 0 && slices.Contains(p.AllowedDomains, strings.ToLower(email[at+1:]))
}

// NewOrgSlug returns a short random identifier used in organization URLs.
func NewOrgSlug() string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
