package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/audit"
	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
	"github.com/FooFishes/EnvArk/internal/i18n"
)

// RequestLogger logs one line per request. A request that failed with an
// internal error also logs the error behind it, which the response hides.
func RequestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			cause := &causeSlot{}
			next.ServeHTTP(rw, r.WithContext(context.WithValue(r.Context(), causeKey{}, cause)))
			level := slog.LevelInfo
			// A sealed server answers 503 to everything until unsealed: no error of its own.
			if rw.status >= 500 && rw.status != http.StatusServiceUnavailable {
				level = slog.LevelError
			}
			attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rw.status,
				"duration_ms", time.Since(start).Milliseconds()}
			if cause.err != nil {
				attrs = append(attrs, "err", cause.err)
			}
			log.Log(r.Context(), level, "request", attrs...)
		})
	}
}

// causeSlot carries the internal error of a failed request from the response
// transformer back to RequestLogger.
type causeSlot struct{ err error }

type causeKey struct{}

// recordCause is a response transformer: it keeps the internal error behind
// an error response, so the request log names it. The body is unchanged.
func recordCause(ctx huma.Context, _ string, v any) (any, error) {
	if p, ok := v.(*apierr.Problem); ok {
		if err := apierr.Cause(p); err != nil {
			if slot, ok := ctx.Context().Value(causeKey{}).(*causeSlot); ok {
				slot.err = err
			}
		}
	}
	return v, nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// CrossOrigin rejects state-changing requests that a browser marks as coming
// from another site, so the session cookie cannot be used for CSRF.
func CrossOrigin() func(http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	return cop.Handler
}

// TrustedProxies decides whether forwarding headers may be believed.
type TrustedProxies []netip.Prefix

// ParseTrustedProxies parses a comma-separated CIDR list.
func ParseTrustedProxies(s string) (TrustedProxies, error) {
	var out TrustedProxies
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (t TrustedProxies) contains(a netip.Addr) bool {
	for _, p := range t {
		if p.Contains(a.Unmap()) {
			return true
		}
	}
	return false
}

// ClientIP returns the client address, following X-Forwarded-For through
// trusted proxies only.
func (t TrustedProxies) ClientIP(remoteAddr string, forwardedFor string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if !t.contains(addr) || forwardedFor == "" {
		return addr.Unmap().String()
	}
	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		if !t.contains(hop) || i == 0 {
			return hop.Unmap().String()
		}
	}
	return addr.Unmap().String()
}

// CodeMachineNotAllowed is returned when a machine identity calls an
// operation meant for logged-in users only.
const CodeMachineNotAllowed = "machine_not_allowed"

// CodeCLINotAllowed is returned when a command-line login calls an operation
// the command-line tools do not need, such as changing settings.
const CodeCLINotAllowed = "cli_not_allowed"

// MachineTokens resolves the bearer access tokens of machine identities.
type MachineTokens interface {
	// Resolve returns the machine principal holding token. Unknown, expired
	// or revoked tokens fail with an *apierr.Problem (401), and so does a
	// client address the identity does not allow (403).
	Resolve(ctx context.Context, token, clientIP string) (*auth.Principal, error)
}

// CLITokens resolves the bearer tokens of users' command-line logins.
type CLITokens interface {
	// Resolve returns the user principal holding token, with CLI set.
	// Unknown, revoked or expired tokens fail with an *apierr.Problem (401).
	Resolve(ctx context.Context, token, clientIP string) (*auth.Principal, error)
}

// Authenticator resolves sessions, machine access tokens and command-line
// logins for operations that require one.
type Authenticator struct {
	API      huma.API
	Sessions *auth.Sessions
	Queries  *gen.Queries
	Proxies  TrustedProxies
	Log      *slog.Logger
	// Machines resolves bearer tokens; without it every bearer token is refused.
	Machines MachineTokens
	// CLI resolves bearer tokens that start with auth.CLITokenPrefix; without
	// it they are refused.
	CLI CLITokens
}

// BearerToken extracts the token of an "Authorization: Bearer <token>" header.
func BearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

// accepts reports whether the operation lists the security scheme.
func accepts(op *huma.Operation, scheme string) bool {
	for _, req := range op.Security {
		if _, ok := req[scheme]; ok {
			return true
		}
	}
	return false
}

// Middleware is a Huma middleware that records the client address for audit
// records and the language asked for, and, for operations with a security requirement, loads the caller:
// the user of a command-line login token or the machine identity of another
// bearer token, else the session and its user. Operations that do not list
// the machine or CLI scheme refuse those callers.
func (a *Authenticator) Middleware(ctx huma.Context, next func(huma.Context)) {
	ip := a.Proxies.ClientIP(ctx.RemoteAddr(), ctx.Header("X-Forwarded-For"))
	reqCtx := i18n.WithLang(ctx.Context(), i18n.ParseAccept(ctx.Header("Accept-Language")))
	ctx = huma.WithContext(ctx, audit.WithRequest(reqCtx, audit.RequestInfo{IP: ip}))

	op := ctx.Operation()
	if len(op.Security) == 0 {
		next(ctx)
		return
	}
	p, prob := a.authenticate(ctx, op, ip)
	if prob != nil {
		WriteProblem(a.API, ctx, prob)
		return
	}
	next(huma.WithContext(ctx, auth.WithPrincipal(ctx.Context(), p)))
}

// Recheck authenticates the caller of a request that is still running, such
// as the change stream, with the same rules as a new request: it fails once
// the session, the access token or the command-line login no longer works.
func (a *Authenticator) Recheck(ctx huma.Context) (*auth.Principal, error) {
	ip := a.Proxies.ClientIP(ctx.RemoteAddr(), ctx.Header("X-Forwarded-For"))
	p, prob := a.authenticate(ctx, ctx.Operation(), ip)
	if prob != nil {
		return nil, prob
	}
	return p, nil
}

// IdleHeader marks a request the Web console sent while the user was away.
const IdleHeader = "X-Envark-Idle"

// Codes for what an agent may not call.
const (
	// CodeAgentNotAllowed: AgentOperations does not let agents call the operation.
	CodeAgentNotAllowed = "agent_not_allowed"
	// CodeAgentNeedsManage: the authorization does not include managing the
	// organization, or every project.
	CodeAgentNeedsManage = "agent_needs_manage"
	// CodeAgentReadOnly: the authorization is for reading only.
	CodeAgentReadOnly = "agent_read_only"
)

// AgentCovers refuses an operation that the authorization does not include
// at all. Which projects it may touch is decided where they are known.
func AgentCovers(op AgentOperation, a *auth.Agent) *apierr.Problem {
	switch {
	case op.Scope == AgentOrg && !a.Manage:
		return apierr.New(http.StatusForbidden, CodeAgentNeedsManage, "the authorization does not include managing the organization; the user can allow it in EnvArk under personal settings")
	case op.Scope == AgentAllProjects && !a.AllProjects:
		return apierr.New(http.StatusForbidden, CodeAgentNeedsManage, "the authorization is for selected projects; this needs every project")
	case (op.Mode == AgentChange || op.Mode == AgentConfirm) && !a.Write:
		return apierr.New(http.StatusForbidden, CodeAgentReadOnly, "the authorization is read-only; the user can allow changes in EnvArk under personal settings")
	}
	return nil
}

type viaKey struct{}

// WithVia marks ctx as a call the MCP endpoint makes with the login of a
// user who confirmed what the named agent prepared. Audit records name both.
func WithVia(ctx context.Context, agent string) context.Context {
	return context.WithValue(ctx, viaKey{}, agent)
}

type agentKey struct{}

// WithAgent marks ctx as a call the MCP endpoint makes within the server for
// an agent it authenticated. Nothing a client sends can set it.
func WithAgent(ctx context.Context, p *auth.Principal) context.Context {
	if p == nil || p.Agent == nil {
		panic("httpapi: WithAgent needs an agent")
	}
	return context.WithValue(ctx, agentKey{}, p)
}

// authenticate loads the caller of an operation with a security requirement.
func (a *Authenticator) authenticate(ctx huma.Context, op *huma.Operation, ip string) (*auth.Principal, *apierr.Problem) {
	if p, ok := ctx.Context().Value(agentKey{}).(*auth.Principal); ok {
		use := AgentOperations[op.OperationID]
		if use.Mode != AgentRead && use.Mode != AgentChange {
			return nil, apierr.New(http.StatusForbidden, CodeAgentNotAllowed, "agents cannot call this operation")
		}
		if prob := AgentCovers(use, p.Agent); prob != nil {
			return nil, prob
		}
		return p, nil
	}
	if token, ok := BearerToken(ctx.Header("Authorization")); ok {
		if strings.HasPrefix(token, auth.CLITokenPrefix) {
			return a.bearer(ctx, op, a.CLI, token, ip, SchemeCLI)
		}
		return a.bearer(ctx, op, a.Machines, token, ip, SchemeMachine)
	}
	if !accepts(op, SchemeSession) {
		return nil, apierr.Unauthenticated()
	}
	cookie, err := huma.ReadCookie(ctx, auth.CookieName)
	if err != nil {
		return nil, apierr.Unauthenticated()
	}
	lookup := a.Sessions.Lookup
	// The Web console marks requests sent while the user is away, such as
	// polls; they do not keep the session alive.
	if ctx.Header(IdleHeader) != "" {
		lookup = a.Sessions.LookupIdle
	}
	sess, err := lookup(ctx.Context(), cookie.Value)
	if err != nil {
		if !errors.Is(err, auth.ErrNoSession) {
			a.Log.ErrorContext(ctx.Context(), "look up session", "err", err)
			return nil, apierr.Internal(err)
		}
		return nil, apierr.Unauthenticated()
	}
	if sess.MFAPending {
		if allowed, _ := op.Metadata[MetaAllowMFAPending].(bool); !allowed {
			return nil, apierr.New(http.StatusUnauthorized, apierr.CodeMFARequired, "second factor required")
		}
	}
	user, err := a.Queries.GetUserByID(ctx.Context(), sess.UserID)
	if err != nil || user.DisabledAt != nil {
		_ = a.Sessions.Delete(ctx.Context(), sess)
		return nil, apierr.Unauthenticated()
	}
	via, _ := ctx.Context().Value(viaKey{}).(string)
	return &auth.Principal{
		Via:             via,
		Session:         sess,
		UserID:          user.ID,
		Username:        user.Username,
		DisplayName:     user.DisplayName,
		IsInstanceAdmin: user.IsInstanceAdmin,
	}, nil
}

// bearerResolver is what MachineTokens and CLITokens have in common.
type bearerResolver interface {
	Resolve(ctx context.Context, token, clientIP string) (*auth.Principal, error)
}

// bearer authenticates a bearer token with resolver and lets its holder
// through only to operations that list scheme.
func (a *Authenticator) bearer(ctx huma.Context, op *huma.Operation, resolver bearerResolver, token, ip, scheme string) (*auth.Principal, *apierr.Problem) {
	if resolver == nil {
		return nil, apierr.Unauthenticated()
	}
	p, err := resolver.Resolve(ctx.Context(), token, ip)
	if err != nil {
		var prob *apierr.Problem
		if !errors.As(err, &prob) {
			prob = apierr.Internal(err)
		}
		if prob.Status >= 500 && a.Log != nil {
			a.Log.ErrorContext(ctx.Context(), "resolve bearer token", "scheme", scheme, "err", err)
		}
		return nil, prob
	}
	if !accepts(op, scheme) {
		if scheme == SchemeCLI {
			return nil, apierr.New(http.StatusForbidden, CodeCLINotAllowed, "command-line logins cannot call this operation")
		}
		return nil, apierr.New(http.StatusForbidden, CodeMachineNotAllowed, "machine identities cannot call this operation")
	}
	return p, nil
}
