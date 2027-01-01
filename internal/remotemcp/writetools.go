package remotemcp

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FooFishes/EnvArk/internal/apierr"
)

// writeTools are the tools only an authorization to write includes.
var writeTools = map[string]bool{
	"create_environment":   true,
	"create_folder":        true,
	"request_key_values":   true,
	"get_input_status":     true,
	"generate_key_value":   true,
	"set_key_to_reference": true,
	"rename_key":           true,
	"delete_keys":          true,
	"run_action":           true,
}

func writing(name, title, desc string, overwrites bool) *mcp.Tool {
	return &mcp.Tool{
		Name: name, Title: title, Description: desc,
		Annotations: &mcp.ToolAnnotations{Title: title, DestructiveHint: ptr(overwrites), OpenWorldHint: ptr(false)},
	}
}

func (c *caller) addWriteTools(srv *mcp.Server) {
	add(srv, writing("create_environment", "Create an environment",
		"Adds an environment to a project, if the authorization includes all of the project's environments. copy_from copies folders and key names from another environment, with empty values.", false), c.createEnvironment)
	add(srv, writing("create_folder", "Create a folder",
		"Adds a folder under an existing one.", false), c.createFolder)
	mcp.AddTool(srv, writing("request_key_values", "Ask the user to enter values",
		"Creates a page in the EnvArk console where the user enters the values of new or existing keys. Returns its link: give it to the user. You learn whether the values were saved, never the values. Name all keys that belong together in one call.", false), c.requestValues)
	status := reading("get_input_status", "Check what the user answered",
		"What came of a page you gave the user: waiting, filled (values entered), done (action confirmed, with its result), waiting_approval, rejected, declined or expired.")
	add(srv, status, c.inputStatus)
	add(srv, writing("generate_key_value", "Set a key to a random value",
		"Generates a random password or token in the server and stores it in a key. The value is not returned.", true), c.generate)
	add(srv, writing("set_key_to_reference", "Make a key take another key's value",
		"The key always has the current value of the source key. Both must be part of this authorization, and the user must be able to read the source.", true), c.reference)
	add(srv, writing("rename_key", "Rename a key",
		"Changes the name of a key and keeps its value and history.", true), c.renameKey)
	mcp.AddTool(srv, writing("delete_keys", "Delete keys",
		"Prepares deleting keys of an environment. Returns a link where the user confirms it.", true), c.deleteKeys)
}

type createEnvironmentIn struct {
	inProject
	Name     string `json:"name" jsonschema:"lowercase letters, digits and hyphens"`
	CopyFrom string `json:"copy_from,omitempty" jsonschema:"environment to copy folders and key names from, without values"`
}

func (c *caller) createEnvironment(ctx context.Context, in createEnvironmentIn) (environmentInfo, error) {
	colors := map[string]string{"prod": "clay", "production": "clay", "staging": "gamboge", "test": "mist", "dev": "celadon"}
	color := colors[in.Name]
	if color == "" {
		color = "graphite"
	}
	body := map[string]any{"name": in.Name, "color": color}
	if in.CopyFrom != "" {
		body["copy_from"] = in.CopyFrom
	}
	var out environmentInfo
	err := c.api(ctx, http.MethodPost, c.at("projects", in.Project, "environments"), body, &out)
	return out, err
}

type createFolderIn struct {
	inEnvironment
	Path string `json:"path" jsonschema:"path of the new folder, e.g. /backend/workers; its parent must exist"`
}

type folderOut struct {
	Path string `json:"path"`
}

func (c *caller) createFolder(ctx context.Context, in createFolderIn) (folderOut, error) {
	i := strings.LastIndexByte(in.Path, '/')
	if i < 0 || i == len(in.Path)-1 {
		return folderOut{}, refuse("invalid_path", "give a path such as /backend")
	}
	parent := in.Path[:i]
	if parent == "" {
		parent = "/"
	}
	var out folderOut
	err := c.api(ctx, http.MethodPost, c.at("projects", in.Project, "environments", in.Environment, "folders"), map[string]any{"parent": parent, "name": in.Path[i+1:]}, &out)
	return out, err
}

type keyIn struct {
	inEnvironment
	Folder  string `json:"folder,omitempty" jsonschema:"folder of the key; the top level / when omitted"`
	Key     string `json:"key" jsonschema:"letters, digits and underscores, e.g. DATABASE_URL"`
	Replace bool   `json:"replace,omitempty" jsonschema:"must be true to replace the value of a key that exists"`
	Note    string `json:"note,omitempty" jsonschema:"why; shown to the people who approve changes of a protected environment"`
}

type changeOut struct {
	Status string `json:"status" jsonschema:"saved, or waiting_approval in a protected environment"`
	// ApprovalRequest is set while the change waits.
	ApprovalRequest *int `json:"approval_request,omitempty" jsonschema:"number for get_approval_request"`
}

// key returns the change that creates a key, or updates it where the agent
// said so; value is what both have in common.
func (c *caller) key(ctx context.Context, in keyIn, value map[string]any) (map[string]any, error) {
	if in.Folder == "" {
		in.Folder = "/"
	}
	v, err := c.environment(ctx, in.Project, in.Environment)
	if err != nil {
		return nil, err
	}
	for _, k := range v.Secrets {
		if k.Folder != in.Folder || k.Key != in.Key {
			continue
		}
		if !in.Replace {
			return nil, refuse(apierr.CodeKeyExists, "the key exists; set replace to true to replace its value")
		}
		value["op"], value["secret_id"], value["expected_version"] = "update", k.ID, k.Version
		return value, nil
	}
	value["op"], value["folder"], value["key"] = "create", in.Folder, in.Key
	return value, nil
}

// apply saves changes, or hands them in for approval where the environment
// is protected.
func (c *caller) apply(ctx context.Context, in inEnvironment, note string, changes []map[string]any) (changeOut, error) {
	var v struct {
		Approval *struct {
			Number int `json:"number"`
		} `json:"approval"`
	}
	body := map[string]any{"changes": changes, "note": c.noteOf(note)}
	if err := c.api(ctx, http.MethodPost, c.at("projects", in.Project, "environments", in.Environment, "changes"), body, &v); err != nil {
		return changeOut{}, err
	}
	if v.Approval != nil {
		return changeOut{Status: statusApproval, ApprovalRequest: &v.Approval.Number}, nil
	}
	return changeOut{Status: "saved"}, nil
}

// noteOf tells approvers which agent a change comes from.
func (c *caller) noteOf(note string) string {
	if note = cleanText(note, 400); note == "" {
		return c.grant.ClientName
	}
	return c.grant.ClientName + ": " + note
}

// Alphabets for generated values.
var alphabets = map[string]string{
	"alphanumeric": "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789",
	"hex":          "0123456789abcdef",
	"base64url":    "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_",
}

type generateIn struct {
	keyIn
	Length   int    `json:"length,omitempty" jsonschema:"characters, 16 to 256; 32 when omitted"`
	Alphabet string `json:"alphabet,omitempty" jsonschema:"alphanumeric (default), hex or base64url"`
}

func (c *caller) generate(ctx context.Context, in generateIn) (changeOut, error) {
	if in.Length == 0 {
		in.Length = 32
	}
	if in.Alphabet == "" {
		in.Alphabet = "alphanumeric"
	}
	chars, ok := alphabets[in.Alphabet]
	if !ok {
		return changeOut{}, refuse(apierr.CodeValidation, "alphabet must be alphanumeric, hex or base64url")
	}
	if in.Length < 16 || in.Length > 256 {
		return changeOut{}, refuse(apierr.CodeValidation, "length must be 16 to 256")
	}
	ch, err := c.key(ctx, in.keyIn, map[string]any{"value_type": "text", "value": random(chars, in.Length)})
	if err != nil {
		return changeOut{}, err
	}
	return c.apply(ctx, in.inEnvironment, in.Note, []map[string]any{ch})
}

func random(chars string, n int) string {
	b := make([]byte, n)
	most := big.NewInt(int64(len(chars)))
	for i := range b {
		k, err := rand.Int(rand.Reader, most)
		if err != nil {
			panic(err)
		}
		b[i] = chars[k.Int64()]
	}
	return string(b)
}

type referenceIn struct {
	keyIn
	SourceProject     string `json:"source_project"`
	SourceEnvironment string `json:"source_environment"`
	SourceFolder      string `json:"source_folder,omitempty" jsonschema:"the top level / when omitted"`
	SourceKey         string `json:"source_key"`
}

func (c *caller) reference(ctx context.Context, in referenceIn) (changeOut, error) {
	if in.SourceFolder == "" {
		in.SourceFolder = "/"
	}
	v, err := c.environment(ctx, in.SourceProject, in.SourceEnvironment)
	if err != nil {
		return changeOut{}, err
	}
	source := ""
	for _, k := range v.Secrets {
		if k.Folder == in.SourceFolder && k.Key == in.SourceKey {
			source = k.ID
		}
	}
	if source == "" {
		return changeOut{}, refuse(apierr.CodeNotFound, fmt.Sprintf("no key %s in folder %s of the source environment", in.SourceKey, in.SourceFolder))
	}
	ch, err := c.key(ctx, in.keyIn, map[string]any{"value_type": "text", "ref_secret_id": source})
	if err != nil {
		return changeOut{}, err
	}
	return c.apply(ctx, in.inEnvironment, in.Note, []map[string]any{ch})
}
