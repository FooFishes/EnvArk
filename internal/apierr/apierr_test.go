package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDefaultCode(t *testing.T) {
	cases := map[int]string{
		http.StatusBadRequest:          CodeBadRequest,
		http.StatusUnauthorized:        CodeUnauthenticated,
		http.StatusForbidden:           CodeForbidden,
		http.StatusNotFound:            CodeNotFound,
		http.StatusConflict:            CodeConflict,
		http.StatusUnprocessableEntity: CodeValidation,
		http.StatusTooManyRequests:     CodeRateLimited,
		http.StatusServiceUnavailable:  CodeSealed,
		http.StatusInternalServerError: CodeInternal,
		http.StatusTeapot:              CodeBadRequest,
	}
	for status, want := range cases {
		if got := DefaultCode(status); got != want {
			t.Errorf("DefaultCode(%d) = %q, want %q", status, got, want)
		}
	}
}

func TestProblem(t *testing.T) {
	p := Conflict(CodeKeyExists, "", Field("body.changes[0].key", CodeKeyExists, "exists"))
	if p.GetStatus() != http.StatusConflict || p.Title != "Conflict" || p.Error() != CodeKeyExists {
		t.Fatalf("unexpected problem %+v", p)
	}
	if got := p.ContentType("application/json"); got != "application/problem+json" {
		t.Fatalf("ContentType = %q", got)
	}
	if got := p.ContentType("application/cbor"); got != "application/cbor" {
		t.Fatalf("ContentType = %q", got)
	}

	var target *Problem
	wrapped := fmt.Errorf("apply: %w", p)
	if !errors.As(wrapped, &target) || target.Code != CodeKeyExists {
		t.Fatal("errors.As did not find the problem")
	}
}

func TestInternalHidesCause(t *testing.T) {
	cause := errors.New("pq: connection refused")
	p := Internal(cause)
	if p.Status != http.StatusInternalServerError || strings.Contains(p.Error(), "connection refused") {
		t.Fatalf("internal problem leaks detail: %+v", p)
	}
	if !errors.Is(Cause(p), cause) {
		t.Fatal("Cause lost the original error")
	}
}
