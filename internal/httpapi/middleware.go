package httpapi

import (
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
)

// RequestLogger logs one line per request.
func RequestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rw, r)
			level := slog.LevelInfo
			if rw.status >= 500 {
				level = slog.LevelError
			}
			log.Log(r.Context(), level, "request",
				"method", r.Method, "path", r.URL.Path, "status", rw.status,
				"duration_ms", time.Since(start).Milliseconds())
		})
	}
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

// Authenticator resolves sessions for operations that require one.
type Authenticator struct {
	API      huma.API
	Sessions *auth.Sessions
	Queries  *gen.Queries
	Proxies  TrustedProxies
	Log      *slog.Logger
}

// Middleware is a Huma middleware that records the client address for audit
// records and, for operations with a security requirement, loads the session
// and the user.
func (a *Authenticator) Middleware(ctx huma.Context, next func(huma.Context)) {
	ip := a.Proxies.ClientIP(ctx.RemoteAddr(), ctx.Header("X-Forwarded-For"))
	ctx = huma.WithContext(ctx, audit.WithRequest(ctx.Context(), audit.RequestInfo{IP: ip}))

	op := ctx.Operation()
	if len(op.Security) == 0 {
		next(ctx)
		return
	}
	cookie, err := huma.ReadCookie(ctx, auth.CookieName)
	if err != nil {
		WriteProblem(a.API, ctx, apierr.Unauthenticated())
		return
	}
	sess, err := a.Sessions.Lookup(ctx.Context(), cookie.Value)
	if err != nil {
		if !errors.Is(err, auth.ErrNoSession) {
			a.Log.ErrorContext(ctx.Context(), "look up session", "err", err)
			WriteProblem(a.API, ctx, apierr.Internal(err))
			return
		}
		WriteProblem(a.API, ctx, apierr.Unauthenticated())
		return
	}
	if sess.MFAPending {
		if allowed, _ := op.Metadata[MetaAllowMFAPending].(bool); !allowed {
			WriteProblem(a.API, ctx, apierr.New(http.StatusUnauthorized, apierr.CodeMFARequired, "second factor required"))
			return
		}
	}
	user, err := a.Queries.GetUserByID(ctx.Context(), sess.UserID)
	if err != nil || user.DisabledAt != nil {
		_ = a.Sessions.Delete(ctx.Context(), sess)
		WriteProblem(a.API, ctx, apierr.Unauthenticated())
		return
	}
	p := &auth.Principal{
		Session:         sess,
		UserID:          user.ID,
		Username:        user.Username,
		DisplayName:     user.DisplayName,
		IsInstanceAdmin: user.IsInstanceAdmin,
	}
	next(huma.WithContext(ctx, auth.WithPrincipal(ctx.Context(), p)))
}
