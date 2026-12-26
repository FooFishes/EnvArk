// Package project reads and writes .envark.yaml, the binding of a project
// directory to an EnvArk project and environment. The file is committed to
// the project's repository, so it holds addresses and names, never values.
package project

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FooFishes/EnvArk/internal/i18n"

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
		return i18n.NewError("each item under certs needs either key or cert", "certs 的每一项都要写明 key 或 cert 中的一个")
	case ce.Key != "" && !ValidKey(ce.Key):
		return i18n.Errorf("certs: %s is not a valid secret name", "certs 中的键名 %s 不正确", ce.Key)
	case ce.Key != "" && (ce.Format != "" || ce.PasswordKey != ""):
		return i18n.Errorf("certs: %s: format and password_key only apply to items with cert", "certs 中的 %s：format 与 password_key 只能用在 cert 项上", ce.Key)
	case ce.Cert != "" && !ValidName(ce.Cert):
		return i18n.Errorf("certs: %s is not a valid certificate name", "certs 中的证书名称 %s 不正确", ce.Cert)
	case ce.Cert != "" && !slices.Contains(CertFormats, ce.FormatOrDefault()):
		return i18n.Errorf("certs: %s: format must be pem, pkcs12, jks or base64, not %s", "certs 中的 %s：format 只能是 pem、pkcs12、jks 或 base64，不能是 %s", ce.Cert, ce.Format)
	case ce.PasswordKey != "" && !ValidKey(ce.PasswordKey):
		return i18n.Errorf("certs: %s: password_key %s is not a valid secret name", "certs 中的 %s：password_key 的键名 %s 不正确", ce.Cert, ce.PasswordKey)
	case (ce.Format == "pkcs12" || ce.Format == "jks") && ce.PasswordKey == "":
		return i18n.Errorf("certs: %s: format %s needs password_key, the secret that holds the export password", "certs 中的 %s：格式为 %s 时要用 password_key 写明存放导出密码的键", ce.Cert, ce.Format)
	}
	return nil
}

// ErrNotFound means no .envark.yaml exists in the directory or above it.
var ErrNotFound = i18n.Errorf("no %s found", "找不到 %s", FileName)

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
		return i18n.Errorf("invalid organization slug %q", "组织标识 %q 不正确", c.Org)
	case !ValidName(c.Project):
		return i18n.Errorf("invalid project name %q", "项目名称 %q 不正确", c.Project)
	case !ValidName(c.Environment):
		return i18n.Errorf("invalid environment name %q", "环境名称 %q 不正确", c.Environment)
	case c.Folder != "" && !ValidFolderPath(c.Folder):
		return i18n.Errorf("invalid folder path %q", "文件夹路径 %q 不正确", c.Folder)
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
			return i18n.Errorf("env_file %s can't be inside secrets_dir", "env_file 的 %s 不能放在 secrets_dir 中", c.EnvFileOrDefault())
		}
	}
	for _, ce := range c.Certs {
		if err := ce.validate(); err != nil {
			return err
		}
		if err := validRelPath(i18n.Textf("certs: path of %s", "certs 中 %s 的导出路径", ce.Name()), ce.Path); err != nil {
			return err
		}
		p := path.Clean(ce.Path)
		if dir != "" && under(p, dir) {
			return i18n.Errorf("certs: %s: path %s can't be inside secrets_dir", "certs 中的 %s：导出路径 %s 不能放在 secrets_dir 中", ce.Name(), ce.Path)
		}
		if seen[p] {
			return i18n.Errorf("certs: %s: path %s is used twice", "certs 中的 %s：导出路径 %s 重复", ce.Name(), ce.Path)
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
		return i18n.Errorf("server address %s is not an http(s) URL", "服务端地址 %s 不是 http(s) 地址", s)
	}
	return nil
}

// NormalizeServer trims the trailing slash so the address can key the keychain.
func NormalizeServer(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

// validRelPath accepts a slash-separated path inside the project directory.
func validRelPath(field any, p string) error {
	if p == "" || strings.ContainsRune(p, '\\') || path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return i18n.Errorf("%s: %s must be a relative path separated by /", "%s 的 %s 要写成以 / 分隔的相对路径", field, p)
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return i18n.Errorf("%s: %s must be inside the project directory", "%s 的 %s 必须在项目目录内", field, p)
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
		return nil, i18n.Errorf("%s is not valid: %w", "%s 的格式不正确：%w", filepath.Join(dir, FileName), err)
	}
	c.Server = NormalizeServer(c.Server)
	if err := c.Validate(); err != nil {
		return nil, i18n.Errorf("%s: %w", "%s：%w", filepath.Join(dir, FileName), err)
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
