// Package project reads and writes .envark.yaml, the binding of a project
// directory to an EnvArk project and environment. The file is committed to
// the project's repository, so it holds addresses and names, never values.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FileName is the binding file at the root of a project directory.
const FileName = ".envark.yaml"

// DefaultEnvFile is where the .env link goes when the binding names none.
const DefaultEnvFile = ".env"

// Config is the content of .envark.yaml.
type Config struct {
	// Server is the base address of the EnvArk server, e.g. https://envark.example.com.
	Server string `yaml:"server"`
	// Org is the organization slug.
	Org     string `yaml:"org"`
	Project string `yaml:"project"`
	// Environment is the default environment of link, run and activate.
	Environment string `yaml:"environment"`
	// Folder limits the keys to one folder and its subfolders; "/" for all.
	Folder string `yaml:"folder,omitempty"`
	// EnvFile is the path of the .env link, relative to the project directory.
	EnvFile string `yaml:"env_file,omitempty"`
	// Certs places file values (certificates, keys) and hosted certificates
	// at paths in the project.
	Certs []CertExport `yaml:"certs,omitempty"`
	// SecretsDir is a directory in the project holding one file per key,
	// for the file secrets of Docker Compose; empty for none.
	SecretsDir string `yaml:"secrets_dir,omitempty"`
}

// CertExport places a file at a path in the project directory, as a link to
// the copy envarkd keeps: the file value of a key, or a hosted certificate of
// the project in a chosen format.
type CertExport struct {
	// Key names a file value of the environment.
	Key string `yaml:"key,omitempty"`
	// Cert names a hosted certificate of the project.
	Cert string `yaml:"cert,omitempty"`
	Path string `yaml:"path"`
	// Format of a hosted certificate: pem (the default), pkcs12, jks or base64.
	Format string `yaml:"format,omitempty"`
	// PasswordKey names the text value that is the export password of a
	// pkcs12 or jks file.
	PasswordKey string `yaml:"password_key,omitempty"`
}

// CertFormats are the formats a hosted certificate is written in.
var CertFormats = []string{"pem", "pkcs12", "jks", "base64"}

// Name is what the entry is called in messages: its key or certificate.
func (ce CertExport) Name() string {
	if ce.Cert != "" {
		return ce.Cert
	}
	return ce.Key
}

// FormatOrDefault is the format of a hosted certificate, pem when unset.
func (ce CertExport) FormatOrDefault() string {
	if ce.Format == "" {
		return "pem"
	}
	return ce.Format
}

func (ce CertExport) validate() error {
	switch {
	case (ce.Key == "") == (ce.Cert == ""):
		return fmt.Errorf("certs: each entry names either key or cert")
	case ce.Key != "" && !ValidKey(ce.Key):
		return fmt.Errorf("certs: %q is not a valid key", ce.Key)
	case ce.Key != "" && (ce.Format != "" || ce.PasswordKey != ""):
		return fmt.Errorf("certs.%s: format and password_key apply to cert entries only", ce.Key)
	case ce.Cert != "" && !ValidName(ce.Cert):
		return fmt.Errorf("certs: %q is not a valid certificate name", ce.Cert)
	case ce.Cert != "" && !slices.Contains(CertFormats, ce.FormatOrDefault()):
		return fmt.Errorf("certs.%s: format %q is not one of pem, pkcs12, jks, base64", ce.Cert, ce.Format)
	case ce.PasswordKey != "" && !ValidKey(ce.PasswordKey):
		return fmt.Errorf("certs.%s: %q is not a valid key", ce.Cert, ce.PasswordKey)
	case (ce.Format == "pkcs12" || ce.Format == "jks") && ce.PasswordKey == "":
		return fmt.Errorf("certs.%s: %s needs password_key, the key holding the export password", ce.Cert, ce.Format)
	}
	return nil
}

// ErrNotFound means no .envark.yaml exists in the directory or above it.
var ErrNotFound = errors.New("no " + FileName + " in this directory or above")

// FolderOrRoot is the bound folder, "/" when unset.
func (c *Config) FolderOrRoot() string {
	if c.Folder == "" {
		return "/"
	}
	return c.Folder
}

// EnvFileOrDefault is the bound .env path, relative to the project directory.
func (c *Config) EnvFileOrDefault() string {
	if c.EnvFile == "" {
		return DefaultEnvFile
	}
	return c.EnvFile
}

// Validate checks every field; the error names the first bad one.
func (c *Config) Validate() error {
	if err := ValidServer(c.Server); err != nil {
		return err
	}
	switch {
	case !ValidName(c.Org):
		return fmt.Errorf("org %q is not a valid organization slug", c.Org)
	case !ValidName(c.Project):
		return fmt.Errorf("project %q is not a valid project name", c.Project)
	case !ValidName(c.Environment):
		return fmt.Errorf("environment %q is not a valid environment name", c.Environment)
	case c.Folder != "" && !ValidFolderPath(c.Folder):
		return fmt.Errorf("folder %q is not a valid folder path", c.Folder)
	}
	if err := validRelPath("env_file", c.EnvFileOrDefault()); err != nil {
		return err
	}
	seen := map[string]bool{path.Clean(c.EnvFileOrDefault()): true}
	dir := ""
	if c.SecretsDir != "" {
		if err := validRelPath("secrets_dir", c.SecretsDir); err != nil {
			return err
		}
		dir = path.Clean(c.SecretsDir)
		if under(path.Clean(c.EnvFileOrDefault()), dir) {
			return fmt.Errorf("env_file: %q is inside secrets_dir", c.EnvFileOrDefault())
		}
	}
	for _, ce := range c.Certs {
		if err := ce.validate(); err != nil {
			return err
		}
		if err := validRelPath("certs."+ce.Name(), ce.Path); err != nil {
			return err
		}
		p := path.Clean(ce.Path)
		if dir != "" && under(p, dir) {
			return fmt.Errorf("certs.%s: path %q is inside secrets_dir", ce.Name(), ce.Path)
		}
		if seen[p] {
			return fmt.Errorf("certs.%s: path %q is used twice", ce.Name(), ce.Path)
		}
		seen[p] = true
	}
	return nil
}

// under reports whether p is dir or a path inside it; both are cleaned.
func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/")
}

// ValidServer checks a server address: http or https, a host, nothing else.
func ValidServer(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("server %q is not an http(s) address", s)
	}
	return nil
}

// NormalizeServer trims the trailing slash so the address can key the keychain.
func NormalizeServer(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

// validRelPath accepts a slash-separated path inside the project directory.
func validRelPath(field, p string) error {
	if p == "" || strings.ContainsRune(p, '\\') || path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return fmt.Errorf("%s: %q must be a relative path with / separators", field, p)
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return fmt.Errorf("%s: %q must stay inside the project directory", field, p)
	}
	return nil
}

// Load reads the binding of a project directory.
func Load(dir string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	c.Server = NormalizeServer(c.Server)
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	return &c, nil
}

// Find looks for .envark.yaml in dir and its parents. It returns the
// project directory and its binding.
func Find(dir string) (string, *Config, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	for {
		c, err := Load(dir)
		if err == nil {
			return dir, c, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return "", nil, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil, ErrNotFound
		}
		dir = parent
	}
}

const fileHeader = `# EnvArk binding of this project, written by envark link.
# Commit it: it holds no secret values. Each developer runs envark link once.
`

// Save writes the binding to dir/.envark.yaml.
func Save(dir string, c *Config) error {
	c.Server = NormalizeServer(c.Server)
	if c.Folder == "/" {
		c.Folder = ""
	}
	if c.EnvFile == DefaultEnvFile {
		c.EnvFile = ""
	}
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, FileName), append([]byte(fileHeader), data...), 0o644)
}
