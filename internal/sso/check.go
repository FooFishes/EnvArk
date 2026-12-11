package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/oauth2"
)

// Reasons a provider fails the check before it is saved. The console shows
// each one in its own words.
const (
	ReasonDiscoveryUnreachable = "discovery_unreachable"
	ReasonDiscoveryStatus      = "discovery_status"
	ReasonDiscoveryInvalid     = "discovery_invalid"
	ReasonIssuerMismatch       = "issuer_mismatch"
	ReasonCodeFlowUnsupported  = "code_flow_unsupported"
	ReasonPKCEUnsupported      = "pkce_unsupported"
	ReasonKeysUnreachable      = "jwks_unreachable"
	ReasonTokenUnreachable     = "token_unreachable"
	ReasonInvalidClient        = "invalid_client"
	ReasonUnauthorizedClient   = "unauthorized_client"
)

// CheckError says why a provider cannot be used.
type CheckError struct {
	Reason string
	// Field is the form field the reason is about: issuer or client_secret.
	Field string
	// Value is safe to show, e.g. the HTTP status or the issuer the provider declares.
	Value any
	err   error
}

func (e *CheckError) Error() string {
	if e.err != nil {
		return fmt.Sprintf("%s: %v", e.Reason, e.err)
	}
	return e.Reason
}

func (e *CheckError) Unwrap() error { return e.err }

// discovery is the part of the OpenID provider metadata EnvArk relies on.
type discovery struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	JWKSURI               string   `json:"jwks_uri"`
	ResponseTypes         []string `json:"response_types_supported"`
	CodeChallengeMethods  []string `json:"code_challenge_methods_supported"`
}

// validIssuer accepts https URLs, and plain http only on loopback addresses
// for local testing.
func validIssuer(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		host := u.Hostname()
		if host == "localhost" {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	default:
		return false
	}
}

// checkProvider connects to a provider the way a login would and reports
// the first thing that would stop users from logging in: the discovery
// document, the code flow with PKCE, the signing keys, and whether the
// token endpoint accepts the client credentials.
func checkProvider(ctx context.Context, client *http.Client, cfg providerConfig, callbackURL string) error {
	wellKnown := strings.TrimSuffix(cfg.Issuer, "/") + "/.well-known/openid-configuration"
	var d discovery
	status, err := getJSON(ctx, client, wellKnown, &d)
	switch {
	case status == 0:
		return &CheckError{Reason: ReasonDiscoveryUnreachable, Field: "issuer", err: err}
	case status != http.StatusOK:
		return &CheckError{Reason: ReasonDiscoveryStatus, Field: "issuer", Value: status}
	case err != nil || d.Issuer == "" || d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSURI == "":
		return &CheckError{Reason: ReasonDiscoveryInvalid, Field: "issuer", err: err}
	case d.Issuer != cfg.Issuer:
		return &CheckError{Reason: ReasonIssuerMismatch, Field: "issuer", Value: d.Issuer}
	case len(d.ResponseTypes) > 0 && !slices.Contains(d.ResponseTypes, "code"):
		return &CheckError{Reason: ReasonCodeFlowUnsupported, Field: "issuer"}
	case len(d.CodeChallengeMethods) > 0 && !slices.Contains(d.CodeChallengeMethods, "S256"):
		return &CheckError{Reason: ReasonPKCEUnsupported, Field: "issuer"}
	}

	var keys struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if status, err := getJSON(ctx, client, d.JWKSURI, &keys); status != http.StatusOK || err != nil || len(keys.Keys) == 0 {
		return &CheckError{Reason: ReasonKeysUnreachable, Field: "issuer", err: err}
	}

	// Redeem a code that cannot exist, sending the credentials both ways a
	// login may send them. A provider that knows the client answers
	// invalid_grant; one that does not trust the credentials answers
	// invalid_client before looking at the code.
	var first *CheckError
	for _, style := range []oauth2.AuthStyle{oauth2.AuthStyleInHeader, oauth2.AuthStyleInParams} {
		ce := probeClient(ctx, client, cfg, d, callbackURL, style)
		if ce == nil {
			return nil
		}
		if first == nil {
			first = ce
		}
	}
	return first
}

// probeClient redeems a made-up code with one way of client authentication.
// It returns nil when the token endpoint accepted the client credentials.
func probeClient(ctx context.Context, client *http.Client, cfg providerConfig, d discovery, callbackURL string, style oauth2.AuthStyle) *CheckError {
	conf := &oauth2.Config{
		ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: callbackURL,
		Endpoint: oauth2.Endpoint{AuthURL: d.AuthorizationEndpoint, TokenURL: d.TokenEndpoint, AuthStyle: style},
	}
	_, err := conf.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), "envark-check-"+randomToken(), oauth2.VerifierOption(oauth2.GenerateVerifier()))
	var re *oauth2.RetrieveError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &re):
		switch {
		case re.ErrorCode == "invalid_client":
			return &CheckError{Reason: ReasonInvalidClient, Field: "client_secret", err: err}
		case re.ErrorCode == "unauthorized_client":
			return &CheckError{Reason: ReasonUnauthorizedClient, Field: "client_id", err: err}
		case re.ErrorCode == "" && re.Response != nil && re.Response.StatusCode == http.StatusUnauthorized:
			return &CheckError{Reason: ReasonInvalidClient, Field: "client_secret", err: err}
		}
		return nil
	default:
		return &CheckError{Reason: ReasonTokenUnreachable, Field: "issuer", err: err}
	}
}

// getJSON fetches a JSON document. status is 0 when the server could not be reached.
func getJSON(ctx context.Context, client *http.Client, u string, v any) (status int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, json.Unmarshal(body, v)
}
