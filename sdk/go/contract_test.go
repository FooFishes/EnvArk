package envark

import (
	"encoding/json"
	"os"
	"testing"
)

// The requests this package sends, checked against the server's contract.
// The test runs in the EnvArk repository, where api/openapi.json lives.
func TestFollowsTheOpenAPIContract(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.json")
	if os.IsNotExist(err) {
		t.Skip("api/openapi.json is not beside this module")
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Ref string `json:"$ref"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	ops := []struct {
		method, path, id string
		fields           []string
	}{
		{"post", "/api/v1/auth/machine/approle", "machineLoginAppRole", []string{"client_id", "secret"}},
		{"post", "/api/v1/auth/machine/oidc", "machineLoginOIDC", []string{"org", "token", "rule"}},
		{"post", "/api/v1/auth/machine/renew", "machineRenewToken", nil},
		{"delete", "/api/v1/auth/machine/token", "machineRevokeToken", nil},
		{"post", "/api/v1/orgs/{org}/projects/{project}/environments/{env}/values", "readEnvironmentValues", []string{"folder", "keys"}},
	}
	for _, o := range ops {
		op, ok := doc.Paths[o.path][o.method]
		if !ok || op.OperationID != o.id {
			t.Errorf("%s %s: no operation %s", o.method, o.path, o.id)
			continue
		}
		if len(o.fields) == 0 {
			continue
		}
		ref := op.RequestBody.Content["application/json"].Schema.Ref
		schema := doc.Components.Schemas[ref[len("#/components/schemas/"):]]
		for _, f := range o.fields {
			if _, ok := schema.Properties[f]; !ok {
				t.Errorf("%s: request has no field %s", o.id, f)
			}
		}
	}
	for name, fields := range map[string][]string{
		"MachineToken":         {"access_token", "expires_at", "expires_in", "org", "renewable"},
		"RenewOutputBody":      {"expires_at"},
		"ReadValuesOutputBody": {"project", "environment", "folder", "values", "unreadable"},
		"Value":                {"folder", "key", "version", "value_type", "value", "file", "file_name", "ref_label"},
		"UnreadableKey":        {"folder", "key", "reason"},
	} {
		schema, ok := doc.Components.Schemas[name]
		if !ok {
			t.Errorf("no schema %s", name)
			continue
		}
		for _, f := range fields {
			if _, ok := schema.Properties[f]; !ok {
				t.Errorf("%s has no field %s", name, f)
			}
		}
	}
}
