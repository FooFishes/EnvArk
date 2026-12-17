// Package httpapi assembles the REST API: the router, the OpenAPI
// description, error handling and authentication.
package httpapi

import (
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/auth"
)

// Prefix is the path prefix of every API operation.
const Prefix = "/api/v1"

// Operation metadata keys.
const (
	// MetaAllowMFAPending lets a session that has passed the password step but
	// not yet the second factor call the operation.
	MetaAllowMFAPending = "envark.allowMFAPending"
)

// APIVersion is the version of the REST contract. It changes only when a
// change breaks existing clients; additions keep it.
const APIVersion = 1

// Security schemes.
const (
	// SchemeSession is the browser session cookie of a logged-in user.
	SchemeSession = "session"
	// SchemeMachine is the bearer access token of a machine identity.
	SchemeMachine = "machine"
	// SchemeCLI is the bearer token of a user's command-line login (envark login).
	SchemeCLI = "cli"
)

// SessionAuth is the security requirement of operations that need a user:
// logged in to the Web console, or through a command-line login, with the
// user's own permissions. Machine identities cannot call them.
var SessionAuth = []map[string][]string{{SchemeSession: {}}, {SchemeCLI: {}}}

// BrowserAuth is for operations of the Web console login itself and of the
// user's account security: finishing a login, confirming identity again,
// password, second factors, e-mail and command-line logins. Command-line
// logins and machine identities cannot call them.
var BrowserAuth = []map[string][]string{{SchemeSession: {}}}

// SessionOrMachineAuth lets logged-in users, machine identities and
// command-line logins call the operation, such as reading keys.
var SessionOrMachineAuth = []map[string][]string{{SchemeSession: {}}, {SchemeMachine: {}}, {SchemeCLI: {}}}

// MachineAuth is for operations only machine identities call, such as
// renewing their access token.
var MachineAuth = []map[string][]string{{SchemeMachine: {}}}

// CLIAuth is for operations only command-line logins call, such as logging
// the device out.
var CLIAuth = []map[string][]string{{SchemeCLI: {}}}

func init() {
	// Every list in a response is sent as [] when empty, never null.
	huma.DefaultArrayNullable = false
	huma.NewError = newError
	huma.NewErrorWithContext = func(_ huma.Context, status int, msg string, errs ...error) huma.StatusError {
		return newError(status, msg, errs...)
	}
}

// newError turns Huma's own errors (validation, parsing) into problems.
func newError(status int, msg string, errs ...error) huma.StatusError {
	p := apierr.New(status, apierr.DefaultCode(status), msg)
	for _, err := range errs {
		if err == nil {
			continue
		}
		var prob *apierr.Problem
		if errors.As(err, &prob) {
			return prob
		}
		var d huma.ErrorDetailer
		if errors.As(err, &d) {
			ed := d.ErrorDetail()
			p.Errors = append(p.Errors, apierr.FieldError{Location: ed.Location, Code: "invalid", Message: ed.Message, Value: ed.Value})
			continue
		}
		p.Errors = append(p.Errors, apierr.FieldError{Code: "invalid", Message: err.Error()})
	}
	return p
}

// API is the assembled API.
type API struct {
	huma.API
	// V1 registers operations under Prefix.
	V1 *huma.Group
}

// New builds the API on router. Handlers are registered afterwards by each module.
func New(router chi.Router, version string) *API {
	cfg := huma.DefaultConfig("EnvArk API", version)
	cfg.Info.Description = "REST API of EnvArk, the self-hosted secrets, certificates and lightweight KMS platform."
	// No $schema links in bodies, no hosted docs page: the contract is exported to api/openapi.json.
	cfg.CreateHooks = nil
	cfg.DocsPath = ""
	cfg.SchemasPath = ""
	cfg.OpenAPIPath = Prefix + "/openapi"
	cfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		SchemeSession: {Type: "apiKey", In: "cookie", Name: auth.CookieName, Description: "Browser session created by logging in."},
		SchemeMachine: {Type: "http", Scheme: "bearer", Description: "Access token of a machine identity, from AppRole login or OIDC federation. Send it as Authorization: Bearer <token>."},
		SchemeCLI:     {Type: "http", Scheme: "bearer", Description: "Token of a user's command-line login from the device login flow (envark login). It starts with evc_. Send it as Authorization: Bearer <token>."},
	}
	cfg.Transformers = append(cfg.Transformers, recordCause)
	api := humachi.New(router, cfg)
	return &API{API: api, V1: huma.NewGroup(api, Prefix)}
}

// WriteProblem writes p as the response, for use in middleware.
func WriteProblem(api huma.API, ctx huma.Context, p *apierr.Problem) {
	ctx.SetHeader("Content-Type", "application/problem+json")
	ctx.SetStatus(p.Status)
	_ = api.Marshal(ctx.BodyWriter(), "application/json", p)
}

// SessionCookie builds the cookie that carries a session token. An empty
// token with maxAge < 0 clears the cookie.
func SessionCookie(token string, secure bool, maxAge int) http.Cookie {
	return http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     Prefix,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	}
}
