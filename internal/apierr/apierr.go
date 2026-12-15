// Package apierr defines the error body of the REST API.
//
// Every failed request returns an RFC 9457 problem document with a stable
// machine-readable Code. Clients show their own text for each code; Title and
// Detail are for logs and API users.
package apierr

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes returned by the API. Clients rely on these values.
const (
	CodeBadRequest         = "bad_request"
	CodeValidation         = "validation_failed"
	CodeUnauthenticated    = "unauthenticated"
	CodeForbidden          = "forbidden"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeInternal           = "internal"
	CodeRateLimited        = "rate_limited"
	CodeSealed             = "sealed"
	CodeNotInitialized     = "not_initialized"
	CodeAlreadyInitialized = "already_initialized"

	CodeInvalidCredentials = "invalid_credentials"
	CodeMFARequired        = "mfa_required"
	CodeInvalidMFACode     = "invalid_mfa_code"
	CodeReauthRequired     = "reauth_required"
	CodeSetupExpired       = "setup_expired"

	CodeNameTaken      = "name_taken"
	CodeKeyExists      = "key_exists"
	CodeStale          = "stale"
	CodeFileTooLarge   = "file_too_large"
	CodeRefInvalid     = "ref_invalid"
	CodeRefIsReference = "ref_is_reference"
	CodeRefAmbiguous   = "ref_ambiguous"
	CodeRefNotReadable = "ref_not_readable"
	CodeFolderNotFound = "folder_not_found"
	CodeNothingToApply = "nothing_to_apply"
	// CodeSyncTargetsBound refuses deleting a project or environment that
	// sync targets are bound to; the detail names them.
	CodeSyncTargetsBound = "sync_targets_bound"
	// CodeDatabasesBound refuses deleting a project that has database
	// connections; the detail names them.
	CodeDatabasesBound = "databases_bound"
	// CodeRotationsBound refuses deleting an environment with keys under
	// automatic rotation; the detail names the keys.
	CodeRotationsBound = "rotations_bound"
	// CodeSecretRotated refuses changing, rolling back or deleting a key
	// whose value automatic rotation owns.
	CodeSecretRotated = "secret_rotated"
)

// FieldError points at one invalid input field.
type FieldError struct {
	// Location of the field, e.g. "body.changes[2].key".
	Location string `json:"location" doc:"Where the error occurred, e.g. body.changes[2].key"`
	Code     string `json:"code" doc:"Stable error code for this field"`
	Message  string `json:"message,omitempty" doc:"Human-readable explanation"`
	Value    any    `json:"value,omitempty" doc:"The offending value, when safe to echo"`
}

// Problem is the body of every error response.
type Problem struct {
	Status int          `json:"status" doc:"HTTP status code"`
	Code   string       `json:"code" doc:"Stable machine-readable error code"`
	Title  string       `json:"title" doc:"Short summary of the problem type"`
	Detail string       `json:"detail,omitempty" doc:"Explanation specific to this occurrence"`
	Errors []FieldError `json:"errors,omitempty" doc:"Field-level errors"`

	cause error
}

func (p *Problem) Error() string {
	if p.Detail != "" {
		return fmt.Sprintf("%s: %s", p.Code, p.Detail)
	}
	return p.Code
}

// GetStatus implements huma.StatusError.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType implements huma.ContentTypeFilter.
func (p *Problem) ContentType(ct string) string {
	if ct == "application/json" {
		return "application/problem+json"
	}
	return ct
}

// New builds a problem with the given status and code.
func New(status int, code, detail string, fields ...FieldError) *Problem {
	return &Problem{Status: status, Code: code, Title: http.StatusText(status), Detail: detail, Errors: fields}
}

// DefaultCode maps an HTTP status to the generic code used when a handler did
// not choose a specific one.
func DefaultCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return CodeBadRequest
	case http.StatusUnauthorized:
		return CodeUnauthenticated
	case http.StatusForbidden:
		return CodeForbidden
	case http.StatusNotFound:
		return CodeNotFound
	case http.StatusConflict:
		return CodeConflict
	case http.StatusUnprocessableEntity:
		return CodeValidation
	case http.StatusTooManyRequests:
		return CodeRateLimited
	case http.StatusServiceUnavailable:
		return CodeSealed
	default:
		if status >= 500 {
			return CodeInternal
		}
		return CodeBadRequest
	}
}

// Helpers for the common cases.

func Unauthenticated() *Problem {
	return New(http.StatusUnauthorized, CodeUnauthenticated, "login required")
}

func Forbidden() *Problem {
	return New(http.StatusForbidden, CodeForbidden, "not allowed to perform this operation")
}

func NotFound(what string) *Problem {
	return New(http.StatusNotFound, CodeNotFound, what+" not found")
}

func Conflict(code, detail string, fields ...FieldError) *Problem {
	return New(http.StatusConflict, code, detail, fields...)
}

func Invalid(fields ...FieldError) *Problem {
	return New(http.StatusUnprocessableEntity, CodeValidation, "validation failed", fields...)
}

func Field(location, code, message string) FieldError {
	return FieldError{Location: location, Code: code, Message: message}
}

// Internal hides the cause from the client; the caller logs it.
func Internal(err error) *Problem {
	// A problem meant for the client passes through, such as one raised
	// inside a transaction.
	var prob *Problem
	if errors.As(err, &prob) {
		return prob
	}
	p := New(http.StatusInternalServerError, CodeInternal, "internal error")
	p.cause = err
	return p
}

// Cause returns the wrapped internal error, if any.
func Cause(err error) error {
	var p *Problem
	if errors.As(err, &p) {
		return p.cause
	}
	return nil
}
