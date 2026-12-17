package version

import (
	"errors"
	"testing"

	"github.com/FooFishes/EnvArk/internal/apierr"
)

func TestCheck(t *testing.T) {
	v := Of("name", []string{"a"}, 3)
	if v != Of("name", []string{"a"}, 3) || v == Of("name", []string{"b"}, 3) {
		t.Fatal("Of is not a function of its fields")
	}
	if Of([]string{}, map[string]any{"a": []int{}}) != Of(nil, nil) {
		t.Fatal("empty and missing values differ")
	}
	if Check("", v) != nil || Check(v, v) != nil {
		t.Fatal("an unchanged resource refused")
	}
	var p *apierr.Problem
	if err := Check(Of("old"), v); !errors.As(err, &p) || p.Status != 409 || p.Code != apierr.CodeStale {
		t.Fatalf("a changed resource: %v", err)
	}
}
