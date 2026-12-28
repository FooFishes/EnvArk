package apierr

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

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
