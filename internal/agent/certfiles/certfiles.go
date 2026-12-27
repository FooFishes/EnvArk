// Package certfiles issues certificates from the private CAs of EnvArk into
// files, and remembers them so envarkd renews each before it expires.
//
// Issuing writes three files into a directory: <name>.crt holds the
// certificate followed by its intermediate CAs, <name>.key its private key,
// and <name>-ca.crt the root CA to trust.
package certfiles

import (
	"context"
	stdcrypto "crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
)

// RenewAt is the share of the validity left when envarkd renews: {30}%.
const RenewAt = 0.30

// Algorithms a local key may use.
var Algorithms = []string{"ecdsa-p256", "ecdsa-p384", "rsa-2048", "rsa-3072", "rsa-4096"}

// Request is what to issue and where to write it.
type Request struct {
	Server   string   `json:"server"`
	Org      string   `json:"org"`
	Project  string   `json:"project"`
	Template string   `json:"template"`
	CN       string   `json:"common_name,omitempty"`
	DNS      []string `json:"dns,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	Days     int      `json:"days,omitempty"`
	// Algorithm is the key algorithm; ecdsa-p256 by default.
	Algorithm string `json:"algorithm,omitempty"`
	// Dir and Name place the files: <Dir>/<Name>.crt and so on.
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// Files are the paths a request writes.
type Files struct{ Cert, Key, Root string }

// Files returns where the request writes.
func (r Request) Files() Files {
	base := filepath.Join(r.Dir, r.Name)
	return Files{Cert: base + ".crt", Key: base + ".key", Root: base + "-ca.crt"}
}

// DefaultName names the files after the common name, the first name or the
// first address, with characters unfit for file names replaced.
func DefaultName(cn string, dns, ips []string) string {
	n := cn
	if n == "" && len(dns) > 0 {
		n = dns[0]
	}
	if n == "" && len(ips) > 0 {
		n = ips[0]
	}
	if n == "" {
		return "cert"
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '*':
			return '_'
		case r == '/' || r == '\\' || r == ':' || r == ' ':
			return '-'
		}
		return r
	}, n)
}

func newKey(alg string) (stdcrypto.Signer, error) {
	switch alg {
	case "", "ecdsa-p256":
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case "ecdsa-p384":
		return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	case "rsa-2048":
		return rsa.GenerateKey(rand.Reader, 2048)
	case "rsa-3072":
		return rsa.GenerateKey(rand.Reader, 3072)
	case "rsa-4096":
		return rsa.GenerateKey(rand.Reader, 4096)
	}
	return nil, i18n.Errorf("unsupported key algorithm %s; choose one of %s", "不支持的密钥算法 %s，可选 %s", alg, i18n.List(Algorithms))
}

// Issue asks the template for a certificate and writes the files. With
// serverKey the server makes the key and returns it once; otherwise the key
// is made here and only a CSR leaves.
func Issue(ctx context.Context, c *api.Client, r Request, serverKey bool) (*api.Issued, error) {
	req := api.IssueRequest{CommonName: r.CN, DNS: r.DNS, IPs: r.IPs, Days: r.Days}
	var key stdcrypto.Signer
	if serverKey {
		req.KeyAlgorithm = r.Algorithm
		if req.KeyAlgorithm == "" {
			req.KeyAlgorithm = "ecdsa-p256"
		}
	} else {
		var err error
		if key, err = newKey(r.Algorithm); err != nil {
			return nil, err
		}
		csr := &x509.CertificateRequest{Subject: pkix.Name{CommonName: r.CN}, DNSNames: r.DNS}
		for _, s := range r.IPs {
			if ip := net.ParseIP(s); ip != nil {
				csr.IPAddresses = append(csr.IPAddresses, ip)
			}
		}
		der, err := x509.CreateCertificateRequest(rand.Reader, csr, key)
		if err != nil {
			return nil, err
		}
		req.CSR = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	}
	out, err := c.IssueCertificate(ctx, r.Org, r.Project, r.Template, req)
	if err != nil {
		return nil, err
	}
	keyPEM := out.PrivateKey
	if key != nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		clear(der)
	}
	f := r.Files()
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return nil, err
	}
	// The key goes first, so a certificate never sits beside the wrong key.
	if err := writeAtomic(f.Key, []byte(keyPEM), 0o600); err != nil {
		return nil, err
	}
	if err := writeAtomic(f.Cert, []byte(out.Certificate+out.Chain), 0o644); err != nil {
		return nil, err
	}
	if err := writeAtomic(f.Root, []byte(out.Root), 0o644); err != nil {
		return nil, err
	}
	return out, nil
}

// writeAtomic replaces path with data through a temporary file beside it.
func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	// Windows keeps only the read-only bit; the directory's ACL applies there.
	_ = tmp.Chmod(perm)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Entry is a certificate envarkd keeps renewed.
type Entry struct {
	Request
	Serial    string    `json:"serial"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	// RenewedAt is when envarkd last renewed it; LastError why it last failed.
	RenewedAt *time.Time `json:"renewed_at,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

// Due reports whether less than RenewAt of the validity is left at now.
func (e Entry) Due(now time.Time) bool {
	total := e.NotAfter.Sub(e.NotBefore)
	if total <= 0 {
		return true
	}
	return float64(e.NotAfter.Sub(now)) < RenewAt*float64(total)
}

// RenewAfter is when the entry becomes due.
func (e Entry) RenewAfter() time.Time {
	total := e.NotAfter.Sub(e.NotBefore)
	return e.NotAfter.Add(-time.Duration(RenewAt * float64(total)))
}

// List is the file of certificates to renew, by certificate path.
type List struct {
	Path string
	mu   sync.Mutex
}

// ListPath is the list in the settings directory dir.
func ListPath(dir string) string { return filepath.Join(dir, "certs.json") }

// Load reads the entries; a missing file has none.
func (l *List) Load() ([]Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.load()
}

func (l *List) load() ([]Entry, error) {
	data, err := os.ReadFile(l.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out struct {
		Certificates []Entry `json:"certificates"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, i18n.Errorf("%s: %w", "%s：%w", l.Path, err)
	}
	return out.Certificates, nil
}

// Put adds or replaces the entry for its certificate file.
func (l *List) Put(e Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	all, err := l.load()
	if err != nil {
		return err
	}
	cert := e.Files().Cert
	all = slices.DeleteFunc(all, func(x Entry) bool { return x.Files().Cert == cert })
	all = append(all, e)
	slices.SortFunc(all, func(a, b Entry) int { return strings.Compare(a.Files().Cert, b.Files().Cert) })
	return l.save(all)
}

// Remove drops the entry for a certificate file and reports whether it was there.
func (l *List) Remove(cert string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	all, err := l.load()
	if err != nil {
		return false, err
	}
	n := len(all)
	all = slices.DeleteFunc(all, func(x Entry) bool { return x.Files().Cert == cert })
	if len(all) == n {
		return false, nil
	}
	return true, l.save(all)
}

func (l *List) save(all []Entry) error {
	if all == nil {
		all = []Entry{}
	}
	data, err := json.MarshalIndent(struct {
		Certificates []Entry `json:"certificates"`
	}{all}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return err
	}
	return writeAtomic(l.Path, data, 0o600)
}

// ClientFor returns a client signed in to a server for an organization.
type ClientFor func(server, org string) (*api.Client, error)

// Result is what one renewal pass did to one certificate.
type Result struct {
	Cert string
	Err  error
}

// RenewDue renews every certificate of the list that is due at now, each
// with a new key made here, and records the outcome. A certificate that
// failed is tried again on the next pass.
func RenewDue(ctx context.Context, l *List, now time.Time, client ClientFor) ([]Result, error) {
	all, err := l.Load()
	if err != nil {
		return nil, err
	}
	var out []Result
	for _, e := range all {
		if !e.Due(now) {
			continue
		}
		res := Result{Cert: e.Files().Cert}
		c, err := client(e.Server, e.Org)
		if err == nil {
			var issued *api.Issued
			if issued, err = Issue(ctx, c, e.Request, false); err == nil {
				t := now
				e.Serial, e.NotBefore, e.NotAfter, e.RenewedAt, e.LastError = issued.Serial, issued.NotBefore, issued.NotAfter, &t, ""
			}
		}
		if err != nil {
			res.Err = err
			e.LastError = err.Error()
		}
		if perr := l.Put(e); perr != nil && res.Err == nil {
			res.Err = perr
		}
		out = append(out, res)
	}
	return out, nil
}
