package api

import (
	"context"
	"net/http"
	"time"
)

// Value is the value of one key.
type Value struct {
	Folder    string  `json:"folder"`
	Key       string  `json:"key"`
	Version   int     `json:"version"`
	ValueType string  `json:"value_type"`
	Value     *string `json:"value,omitempty"`
	File      []byte  `json:"file,omitempty"`
	FileName  *string `json:"file_name,omitempty"`
	RefLabel  *string `json:"ref_label,omitempty"`
}

// IsFile reports whether the value is a file, such as a certificate.
func (v Value) IsFile() bool { return v.ValueType == "file" }

// Text is the value of a text key, "" for files.
func (v Value) Text() string {
	if v.Value == nil {
		return ""
	}
	return *v.Value
}

// Unreadable is a key the caller can list but whose value did not come back.
type Unreadable struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// Values is every readable value of an environment folder.
type Values struct {
	Project     string       `json:"project"`
	Environment string       `json:"environment"`
	Folder      string       `json:"folder"`
	Values      []Value      `json:"values"`
	Unreadable  []Unreadable `json:"unreadable"`
	// ReadAt is when the client received them.
	ReadAt time.Time `json:"-"`
}

// ReadValues reads every value the caller may read in a folder of an
// environment and its subfolders. The server records each value read.
func (c *Client) ReadValues(ctx context.Context, org, project, env, folder string) (*Values, error) {
	var out Values
	body := map[string]string{}
	if folder != "" && folder != "/" {
		body["folder"] = folder
	}
	path := "/orgs/" + esc(org) + "/projects/" + esc(project) + "/environments/" + esc(env) + "/values"
	if err := c.call(ctx, http.MethodPost, path, body, &out, true); err != nil {
		return nil, err
	}
	out.ReadAt = time.Now()
	return &out, nil
}

// EnvironmentSummary names an environment of a project.
type EnvironmentSummary struct {
	Name string `json:"name"`
}

// Project is a project with its environments.
type Project struct {
	Name         string               `json:"name"`
	Environments []EnvironmentSummary `json:"environments"`
}

// GetProject reads a project and the names of its environments.
func (c *Client) GetProject(ctx context.Context, org, project string) (*Project, error) {
	var out Project
	if err := c.call(ctx, http.MethodGet, "/orgs/"+esc(org)+"/projects/"+esc(project), nil, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// UnreadableKeys names the keys whose value did not come back.
func (v *Values) UnreadableKeys() []string {
	out := make([]string, 0, len(v.Unreadable))
	for _, u := range v.Unreadable {
		out = append(out, u.Key)
	}
	return out
}
