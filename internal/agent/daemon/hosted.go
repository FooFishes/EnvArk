package daemon

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/usererr"
)

// hostedPoll is how often envarkd checks the hosted certificates of linked
// projects for a new version.
var hostedPoll = 10 * time.Second

// hostedDir is the store directory of a link's hosted certificates.
const hostedDir = "hosted"

var hostedExt = map[string]string{"pem": ".pem", "pkcs12": ".p12", "jks": ".jks", "base64": ".txt"}

// hostedWritten is what envarkd last wrote for one hosted certificate entry.
type hostedWritten struct {
	version  int
	password string
	keyless  bool
}

// hostedFile is the stored file of a hosted certificate entry.
func (d *Daemon) hostedFile(l *link, ce project.CertExport) string {
	return d.Store.Path(l.id, hostedDir, ce.Cert+"-"+ce.FormatOrDefault()+hostedExt[ce.FormatOrDefault()])
}

// certTarget is the stored file an entry of certs links to.
func (d *Daemon) certTarget(l *link, ce project.CertExport) (string, error) {
	if ce.Cert != "" {
		return d.hostedFile(l, ce), nil
	}
	return d.certFile(l, ce.Key)
}

// writeHosted writes the hosted certificates the binding names, each time
// one has a new version. Every download is recorded in the audit log, so an
// unchanged certificate is not downloaded again.
func (d *Daemon) writeHosted(ctx context.Context, l *link, c *api.Client, cfg *project.Config, text map[string]string) ([]string, error) {
	var notices []string
	written := map[string]hostedWritten{}
	l.mu.Lock()
	prev := l.hosted
	l.mu.Unlock()
	for _, ce := range cfg.Certs {
		if ce.Cert == "" {
			continue
		}
		id := path.Clean(ce.Path)
		password := ""
		if ce.PasswordKey != "" {
			v, ok := text[ce.PasswordKey]
			if !ok {
				return nil, fmt.Errorf(".envark.yaml 中证书 %s 的 password_key %s 不在 %s/%s 环境中，或不是可以读取的文本值", ce.Cert, ce.PasswordKey, cfg.Project, cfg.Environment)
			}
			password = v
		}
		// Errors name the certificate without its status: a missing
		// certificate does not end access to the environment.
		file := d.hostedFile(l, ce)
		cur, err := c.GetCertificate(ctx, cfg.Org, cfg.Project, ce.Cert)
		if err != nil {
			d.wipeLostCert(l, file, err)
			return nil, certFailed(err, ce, cfg)
		}
		w, ok := prev[id]
		if _, statErr := os.Stat(file); ok && statErr == nil && w.version == cur.Current.Version && w.password == password {
			written[id] = w
			if w.keyless {
				notices = append(notices, keylessNotice(ce))
			}
			continue
		}
		out, err := c.ExportCertificate(ctx, cfg.Org, cfg.Project, ce.Cert, api.CertExport{
			Format: ce.FormatOrDefault(), Password: password, Version: cur.Current.Version,
		})
		if err != nil {
			d.wipeLostCert(l, file, err)
			return nil, certFailed(err, ce, cfg)
		}
		if err := d.Store.Write(filepath.Join(l.id, hostedDir, filepath.Base(file)), out.Content); err != nil {
			return nil, fmt.Errorf("写入托管证书 %s 失败：%v", ce.Cert, err)
		}
		w = hostedWritten{version: cur.Current.Version, password: password, keyless: !out.PrivateKey}
		written[id] = w
		if w.keyless {
			notices = append(notices, keylessNotice(ce))
			d.Log.Warn("hosted certificate written without its private key", "dir", l.dir, "cert", ce.Cert)
		}
		d.Log.Info("hosted certificate written", "dir", l.dir, "cert", ce.Cert, "version", w.version)
	}
	l.mu.Lock()
	l.hosted = written
	l.mu.Unlock()
	return notices, nil
}

// certFailed words a failure to download a hosted certificate. It drops the
// status of the cause: a certificate that cannot be read does not end access
// to the environment.
func certFailed(err error, ce project.CertExport, cfg *project.Config) error {
	switch api.Code(err) {
	case "not_found":
		return fmt.Errorf("找不到项目 %s 中的托管证书 %s，或没有查看权限：检查 .envark.yaml 的 certs", cfg.Project, ce.Cert)
	case "forbidden":
		return fmt.Errorf("没有下载托管证书 %s 的权限", ce.Cert)
	case "format_unavailable":
		return fmt.Errorf("托管证书 %s 不能导出为 %s：只有私钥的证书只能导出为 pem 或 base64", ce.Cert, ce.FormatOrDefault())
	case "export_password_required":
		return fmt.Errorf("托管证书 %s 导出为 %s 需要导出密码：在 .envark.yaml 中用 password_key 写明存放密码的键", ce.Cert, ce.FormatOrDefault())
	case "export_password_too_short":
		return fmt.Errorf("托管证书 %s 的导出密码至少 6 位：%s 的值太短", ce.Cert, ce.PasswordKey)
	case "export_password_invalid":
		return fmt.Errorf("托管证书 %s 的导出密码不能包含非 ASCII 字符：检查 %s 的值", ce.Cert, ce.PasswordKey)
	}
	return fmt.Errorf("下载托管证书 %s 失败：%s", ce.Cert, usererr.Server(err, nil).Error())
}

// wipeLostCert wipes a hosted certificate the credentials may no longer
// download, or that is gone: the old file does not stay behind.
func (d *Daemon) wipeLostCert(l *link, file string, err error) {
	switch api.Status(err) {
	case 403, 404:
	default:
		return
	}
	if _, statErr := os.Stat(file); statErr != nil {
		return
	}
	if rel, relErr := filepath.Rel(d.Store.Root(), file); relErr == nil {
		_ = d.Store.WipeDir(rel)
		d.Log.Warn("hosted certificate wiped: access ended", "dir", l.dir, "file", file, "status", api.Status(err))
	}
}

func keylessNotice(ce project.CertExport) string {
	return fmt.Sprintf("%s 只包含证书 %s：没有「下载私钥」权限，或证书没有私钥", ce.Path, ce.Cert)
}

// hostedLoop kicks a link whose hosted certificate has a new version.
func (d *Daemon) hostedLoop(ctx context.Context) {
	t := time.NewTicker(hostedPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if d.isLocked() {
			continue
		}
		d.mu.Lock()
		links := make([]*link, 0, len(d.links))
		for _, l := range d.links {
			links = append(links, l)
		}
		d.mu.Unlock()
		for _, l := range links {
			if d.hostedChanged(ctx, l) {
				kick(l)
			}
		}
	}
}

// hostedChanged reports whether a hosted certificate of the link has a
// version other than the one written.
func (d *Daemon) hostedChanged(ctx context.Context, l *link) bool {
	cfg := l.config()
	l.mu.Lock()
	written := l.hosted
	l.mu.Unlock()
	var c *client
	for _, ce := range cfg.Certs {
		if ce.Cert == "" {
			continue
		}
		if c == nil {
			var err error
			if c, err = d.clientFor(cfg.Server, cfg.Org); err != nil {
				return false
			}
		}
		cur, err := c.api.GetCertificate(ctx, cfg.Org, cfg.Project, ce.Cert)
		if err != nil {
			return false
		}
		if w, ok := written[path.Clean(ce.Path)]; !ok || w.version != cur.Current.Version {
			return true
		}
	}
	return false
}
