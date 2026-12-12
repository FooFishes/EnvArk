package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Jenkins pushes to the Credentials of a Jenkins controller: the global
// store, or the store of one folder. Text keys become "Secret text"
// credentials and file keys "Secret file" credentials, with the key name as
// the credential ID. The credential is a user name and API token, written as
// user:token; requests with an API token need no CSRF crumb.
type Jenkins struct{}

// JenkinsConfig is the non-secret setting of a Jenkins target.
type JenkinsConfig struct {
	// URL is the root of the controller, e.g. https://ci.example.com.
	URL string `json:"url"`
	// Folder, when set, is the full name of a folder job, e.g. team/app;
	// credentials go to that folder's store instead of the global one.
	Folder string `json:"folder,omitempty"`
}

var jenkinsFolder = regexp.MustCompile(`^[^/\s][^/]*(/[^/\s][^/]*)*$`)

func (Jenkins) Kind() string { return "jenkins" }

func (Jenkins) Validate(raw json.RawMessage) (json.RawMessage, map[string]string) {
	var c JenkinsConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, map[string]string{"url": "invalid"}
	}
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	c.Folder = strings.Trim(strings.TrimSpace(c.Folder), "/")
	bad := map[string]string{}
	if u, err := url.Parse(c.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		bad["url"] = "invalid"
	}
	if c.Folder != "" && !jenkinsFolder.MatchString(c.Folder) {
		bad["folder"] = "invalid"
	}
	if len(bad) > 0 {
		return nil, bad
	}
	out, _ := json.Marshal(c)
	return out, nil
}

// Key names are always valid credential IDs.
func (Jenkins) CheckName(string) string { return "" }
func (Jenkins) CheckValue(Value) string  { return "" }

func (Jenkins) Describe(raw json.RawMessage) string {
	var c JenkinsConfig
	_ = json.Unmarshal(raw, &c)
	if c.Folder != "" {
		return c.URL + " (" + c.Folder + ")"
	}
	return c.URL
}

func (Jenkins) Open(raw json.RawMessage, credential string) (Pusher, error) {
	var c JenkinsConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	user, token, _ := strings.Cut(credential, ":")
	store := c.URL + "/credentials/store/system/domain/_"
	if c.Folder != "" {
		var b strings.Builder
		b.WriteString(c.URL)
		for _, part := range strings.Split(c.Folder, "/") {
			b.WriteString("/job/" + url.PathEscape(part))
		}
		store = b.String() + "/credentials/store/folder/domain/_"
	}
	return &jenkinsPusher{store: store, user: user, token: token}, nil
}

type jenkinsPusher struct {
	store, user, token string
}

func (j *jenkinsPusher) do(ctx context.Context, method, u, contentType string, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.SetBasicAuth(j.user, j.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return 0, Fail(ReasonUnreachable, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return resp.StatusCode, StatusError(resp.StatusCode, string(b))
	}
	return resp.StatusCode, nil
}

// credentialXML renders the credential as Jenkins stores it. Jenkins encrypts
// the secret when it saves; a file's bytes go as Base64.
func credentialXML(v Value) []byte {
	type text struct {
		XMLName     xml.Name `xml:"org.jenkinsci.plugins.plaincredentials.impl.StringCredentialsImpl"`
		Scope       string   `xml:"scope"`
		ID          string   `xml:"id"`
		Description string   `xml:"description"`
		Secret      string   `xml:"secret"`
	}
	type file struct {
		XMLName     xml.Name `xml:"org.jenkinsci.plugins.plaincredentials.impl.FileCredentialsImpl"`
		Scope       string   `xml:"scope"`
		ID          string   `xml:"id"`
		Description string   `xml:"description"`
		FileName    string   `xml:"fileName"`
		SecretBytes string   `xml:"secretBytes"`
	}
	const desc = "Managed by EnvArk"
	var doc any = text{Scope: "GLOBAL", ID: v.Name, Description: desc, Secret: string(v.Data)}
	if v.File {
		name := v.FileName
		if name == "" {
			name = v.Name
		}
		doc = file{Scope: "GLOBAL", ID: v.Name, Description: desc, FileName: name, SecretBytes: base64.StdEncoding.EncodeToString(v.Data)}
	}
	b, _ := xml.Marshal(doc)
	return append([]byte(xml.Header), b...)
}

// Put replaces the credential's configuration, or creates it when there is
// none. Replacing keeps jobs that use the ID working.
func (j *jenkinsPusher) Put(ctx context.Context, v Value) error {
	body := credentialXML(v)
	status, err := j.do(ctx, http.MethodPost, j.store+"/credential/"+url.PathEscape(v.Name)+"/config.xml", "application/xml", body)
	if status != http.StatusNotFound {
		return err
	}
	_, err = j.do(ctx, http.MethodPost, j.store+"/createCredentials", "application/xml", body)
	return err
}

func (j *jenkinsPusher) Delete(ctx context.Context, name string) error {
	status, err := j.do(ctx, http.MethodPost, j.store+"/credential/"+url.PathEscape(name)+"/doDelete", "", nil)
	if status == http.StatusNotFound {
		return nil
	}
	return err
}

func (j *jenkinsPusher) Test(ctx context.Context) error {
	_, err := j.do(ctx, http.MethodGet, j.store+"/api/json", "", nil)
	return err
}
