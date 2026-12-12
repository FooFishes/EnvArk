// Package providers pushes keys to external platforms: GitHub Actions,
// Jenkins, Cloudflare Workers and Docker. Each platform has a Provider that
// validates its settings and opens a Pusher with the stored credential.
//
// A Pusher only creates, replaces and deletes single keys by name. Deciding
// which keys to push, and remembering what was pushed, belongs to the sync
// engine (internal/providers/extsync).
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Value is one key as it is pushed.
type Value struct {
	Name string
	// Data is the value: text for single-line and multi-line keys, the raw
	// bytes for file keys.
	Data []byte
	// File is set for file keys; FileName is the uploaded file name.
	File     bool
	FileName string
}

// Pusher writes keys to one platform location.
type Pusher interface {
	// Put creates the key or replaces its value.
	Put(ctx context.Context, v Value) error
	// Delete removes the key. A key that is already gone is not an error.
	Delete(ctx context.Context, name string) error
	// Test proves the credential may write keys at the location without
	// changing anything.
	Test(ctx context.Context) error
}

// Field is a setting the Web console shows in the form of a provider.
type Field struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	// Secret fields are the credential: write-only, never returned.
	Secret bool `json:"secret,omitempty"`
}

// Provider is one kind of platform.
type Provider interface {
	// Kind is the stored name: github, jenkins, cloudflare, docker.
	Kind() string
	// Validate checks the non-secret settings and returns them normalized,
	// or field errors keyed by setting name.
	Validate(config json.RawMessage) (json.RawMessage, map[string]string)
	// CheckName returns why the platform refuses a key name, or "".
	CheckName(name string) string
	// CheckValue returns why the platform refuses a value, or "".
	CheckValue(v Value) string
	// Open builds a pusher from validated settings and the credential.
	Open(config json.RawMessage, credential string) (Pusher, error)
	// Describe renders the location for lists, e.g. octo/app (production).
	Describe(config json.RawMessage) string
}

// Reasons a push fails; the Web console shows a message for each.
const (
	// ReasonUnreachable: no connection, DNS failure or timeout.
	ReasonUnreachable = "platform_unreachable"
	// ReasonDenied: the credential is wrong, expired or lacks permission.
	ReasonDenied = "platform_denied"
	// ReasonNotFound: the repository, folder, account or script does not exist.
	ReasonNotFound = "platform_not_found"
	// ReasonRejected: the platform refused one key, e.g. its value is too
	// large. Other keys still go through.
	ReasonRejected = "platform_rejected"
	// ReasonFailed: anything else, e.g. a server error at the platform.
	ReasonFailed = "platform_failed"
)

// Error is a failed platform call with its reason.
type Error struct {
	Reason string
	Err    error
}

func (e *Error) Error() string { return e.Reason + ": " + e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// ReasonOf returns the reason of a platform failure, ReasonFailed when unknown.
func ReasonOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Reason
	}
	if isNetwork(err) {
		return ReasonUnreachable
	}
	return ReasonFailed
}

// DetailOf returns what the platform or the network said, without the reason,
// which the Web console shows as text of its own.
func DetailOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// Fail wraps err with a reason.
func Fail(reason string, err error) error { return &Error{Reason: reason, Err: err} }

// isNetwork reports whether err means the platform could not be reached.
func isNetwork(err error) bool {
	var ne net.Error
	var ue *url.Error
	return errors.As(err, &ne) || (errors.As(err, &ue) && !errors.Is(err, context.Canceled)) ||
		errors.Is(err, context.DeadlineExceeded)
}

// StatusError maps an HTTP status of a platform API to a reason.
func StatusError(status int, body string) error {
	if len(body) > 300 {
		body = body[:300] + "…"
	}
	err := fmt.Errorf("HTTP %d: %s", status, body)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return Fail(ReasonDenied, err)
	case status == http.StatusNotFound:
		return Fail(ReasonNotFound, err)
	case status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity || status == http.StatusBadRequest:
		return Fail(ReasonRejected, err)
	default:
		return Fail(ReasonFailed, err)
	}
}

// HTTPClient is the client every provider uses unless a test replaces it.
var HTTPClient = &http.Client{Timeout: 30 * time.Second}

// Registry lists the providers by kind.
type Registry map[string]Provider

// Default returns the providers delivered in this release.
func Default() Registry {
	r := Registry{}
	for _, p := range []Provider{GitHub{}, Jenkins{}, Cloudflare{}} {
		r[p.Kind()] = p
	}
	return r
}
