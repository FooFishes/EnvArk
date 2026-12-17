package project

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	in := &Config{
		Server:      "https://envark.example.com/",
		Org:         "acme",
		Project:     "payments",
		Environment: "dev",
		Folder:      "/",
		EnvFile:     ".env",
		Certs:       []CertExport{{Key: "TLS_CERT", Path: "certs/tls.pem"}},
	}
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, FileName))
	text := string(data)
	for _, want := range []string{"# EnvArk binding", "server: https://envark.example.com\n", "org: acme", "environment: dev", "key: TLS_CERT"} {
		if !strings.Contains(text, want) {
			t.Errorf("file lacks %q:\n%s", want, text)
		}
	}
	for _, absent := range []string{"folder:", "env_file:"} {
		if strings.Contains(text, absent) {
			t.Errorf("defaults should be left out, found %q:\n%s", absent, text)
		}
	}

	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Server != "https://envark.example.com" || got.Project != "payments" || got.FolderOrRoot() != "/" ||
		got.EnvFileOrDefault() != ".env" || len(got.Certs) != 1 || got.Certs[0].Path != "certs/tls.pem" {
		t.Fatalf("loaded %+v", got)
	}
}

func TestFindWalksUp(t *testing.T) {
	root := t.TempDir()
	if err := Save(root, &Config{Server: "http://localhost:8080", Org: "acme", Project: "web", Environment: "dev", Folder: "/api"}); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "src", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, c, err := Find(sub)
	if err != nil {
		t.Fatal(err)
	}
	if dir != root || c.Folder != "/api" {
		t.Fatalf("Find = %s %+v", dir, c)
	}
	if _, _, err := Find(t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Find in an unbound directory = %v", err)
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	cases := map[string]string{
		"unknown field":        "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ntoken: abc\n",
		"bad server":           "server: ftp://e.example\norg: acme\nproject: web\nenvironment: dev\n",
		"server with user":     "server: https://me:pw@e.example\norg: acme\nproject: web\nenvironment: dev\n",
		"missing env":          "server: https://e.example\norg: acme\nproject: web\n",
		"bad folder":           "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nfolder: payment\n",
		"env file outside":     "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nenv_file: ../.env\n",
		"env file in git":      "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nenv_file: .git/env\n",
		"absolute cert":        "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - key: TLS\n    path: /etc/tls.pem\n",
		"cert on env file":     "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - key: TLS\n    path: .env\n",
		"bad cert key":         "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - key: 1TLS\n    path: tls.pem\n",
		"secrets outside":      "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nsecrets_dir: ../secrets\n",
		"secrets on env":       "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nsecrets_dir: .env\n",
		"env in secrets":       "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nenv_file: secrets/.env\nsecrets_dir: secrets\n",
		"cert in secrets":      "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\nsecrets_dir: secrets\ncerts:\n  - key: TLS\n    path: secrets/tls.pem\n",
		"key and cert":         "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - key: TLS\n    cert: api\n    path: tls.pem\n",
		"neither key nor cert": "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - path: tls.pem\n",
		"bad cert name":        "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - cert: API\n    path: tls.pem\n",
		"bad format":           "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - cert: api\n    format: der\n    path: tls.der\n",
		"format on a key":      "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - key: TLS\n    format: pem\n    path: tls.pem\n",
		"p12 without password": "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - cert: api\n    format: pkcs12\n    path: api.p12\n",
		"bad password key":     "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n  - cert: api\n    format: jks\n    password_key: 1PW\n    path: api.jks\n",
	}
	for name, body := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil {
			t.Errorf("%s: Load succeeded", name)
		}
	}
}

func TestHostedCertEntry(t *testing.T) {
	dir := t.TempDir()
	body := "server: https://e.example\norg: acme\nproject: web\nenvironment: dev\ncerts:\n" +
		"  - cert: api\n    path: tls/api.pem\n" +
		"  - cert: android\n    format: jks\n    password_key: JKS_PASSWORD\n    path: android.jks\n"
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Certs[0].FormatOrDefault() != "pem" || cfg.Certs[1].PasswordKey != "JKS_PASSWORD" || cfg.Certs[1].Name() != "android" {
		t.Fatalf("certs = %+v", cfg.Certs)
	}
}
