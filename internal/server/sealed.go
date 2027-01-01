package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// sealedOpen are the API paths a sealed server still serves: what the Web
// console needs to show the unseal page, and unsealing itself.
var sealedOpen = map[string]bool{
	"/api/v1/meta":         true,
	"/api/v1/unseal":       true,
	"/api/v1/unseal/login": true,
}

// sealedGate refuses every API request but unsealing while the root key is
// not loaded.
func sealedGate(keys *seal.Keyring) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			guarded := strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/oauth/") || r.URL.Path == "/mcp"
			if keys.Sealed() && guarded && !sealedOpen[r.URL.Path] {
				p := apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "the server is sealed: unseal it in the Web console")
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(p.Status)
				_ = json.NewEncoder(w).Encode(p)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
