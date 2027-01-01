package remotemcp

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FooFishes/EnvArk/internal/auth"
	"github.com/FooFishes/EnvArk/internal/db/gen"
)

// listed returns the tools an authorization includes, as an agent sees them.
func listed(t *testing.T, write bool) map[string]*mcp.Tool {
	t.Helper()
	c := &caller{s: &Service{}, p: &auth.Principal{Agent: &auth.Agent{}}, grant: gen.GetAgentGrantRow{Write: write}}
	near, far := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := c.server().Connect(ctx, near, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, far, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out := map[string]*mcp.Tool{}
	for tool, err := range s.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		out[tool.Name] = tool
	}
	return out
}

// The tools an agent is not offered without write access are exactly those
// that serveMCP refuses, and those that say they only read.
func TestWriteTools(t *testing.T) {
	read, all := listed(t, false), listed(t, true)
	for name, tool := range all {
		if _, ok := read[name]; ok == writeTools[name] {
			t.Errorf("%s: in writeTools %v, offered for reading %v", name, writeTools[name], ok)
		}
		if readOnly := tool.Annotations.ReadOnlyHint; readOnly == writeTools[name] && name != "get_input_status" {
			t.Errorf("%s: read-only hint %v", name, readOnly)
		}
	}
	for name := range writeTools {
		if all[name] == nil {
			t.Errorf("no tool %s", name)
		}
	}
}

// No tool takes a value or says that it returns one: a secret would end up
// in the agent's conversation.
func TestToolsHaveNoValueField(t *testing.T) {
	field := regexp.MustCompile(`^(values?|secret|secret_value|plaintext|content|password|token|private_key)$`)
	var walk func(tool string, v any)
	walk = func(tool string, v any) {
		switch v := v.(type) {
		case map[string]any:
			if props, ok := v["properties"].(map[string]any); ok {
				for name := range props {
					if field.MatchString(name) {
						t.Errorf("%s has a field %q", tool, name)
					}
				}
			}
			for _, x := range v {
				walk(tool, x)
			}
		case []any:
			for _, x := range v {
				walk(tool, x)
			}
		}
	}
	for name, tool := range listed(t, true) {
		b, err := json.Marshal([]any{tool.InputSchema, tool.OutputSchema})
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		walk(name, v)
	}
}

func TestCallsWriteTool(t *testing.T) {
	for body, want := range map[string]bool{
		`{"method":"tools/call","params":{"name":"generate_key_value"}}`: true,
		`{"method":"tools/call","params":{"name":"list_keys"}}`:          false,
		`{"method":"tools/list"}`:                                        false,
		`[`:                                                              false,
	} {
		if got := callsWriteTool([]byte(body)); got != want {
			t.Errorf("%s: %v", body, got)
		}
	}
}

func TestRandom(t *testing.T) {
	for name, chars := range alphabets {
		v := random(chars, 200)
		if len(v) != 200 || strings.Trim(v, chars) != "" {
			t.Errorf("%s: %q", name, v)
		}
	}
	if random(alphabets["hex"], 32) == random(alphabets["hex"], 32) {
		t.Error("the same value twice")
	}
}
