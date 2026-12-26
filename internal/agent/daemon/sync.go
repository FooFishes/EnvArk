package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/dotenv"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/runenv"
	"github.com/FooFishes/EnvArk/internal/agent/usererr"
)

// sync reads a linked environment and rewrites its files in the store.
func (d *Daemon) sync(ctx context.Context, l *link) error {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	keys, err := d.syncLocked(ctx, l)
	l.mu.Lock()
	l.err = err
	if err == nil {
		l.keys = keys.vars
		l.notices = keys.notices
		l.syncedAt = time.Now()
	}
	l.mu.Unlock()
	return err
}

// synced is the outcome of a sync: the number of variables and what the
// developer should know about the files written.
type synced struct {
	vars    int
	notices []i18n.Text
}

// syncLocked writes the files.
func (d *Daemon) syncLocked(ctx context.Context, l *link) (synced, error) {
	cfg := l.config()
	c, err := d.clientFor(cfg.Server, cfg.Org)
	if err != nil {
		return synced{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	values, err := c.api.ReadValues(ctx, cfg.Org, cfg.Project, cfg.Environment, cfg.FolderOrRoot())
	if err != nil {
		return synced{}, readFailed(err, cfg)
	}
	if d.isLocked() {
		return synced{}, i18n.NewError("the screen is locked; secret files will be written again on unlock", "系统已锁屏，解锁后重新写入密钥文件")
	}
	filesDir := d.Store.Path(l.id, "files")
	vars := runenv.FromValues(values.Values, filesDir)

	// File values first, so the .env never names a file not yet written.
	for key, f := range vars.Files {
		if err := d.Store.Write(filepath.Join(l.id, "files", key, f.Name), f.Content); err != nil {
			return synced{}, writeFailed(err)
		}
		d.removeOthers(filepath.Join(filesDir, key), f.Name)
	}
	if err := d.writeSecretsDir(l, cfg, vars); err != nil {
		return synced{}, writeFailed(err)
	}
	text := map[string]string{}
	for _, v := range vars.Vars {
		if _, file := vars.Files[v.Name]; !file {
			text[v.Name] = v.Value
		}
	}
	notices, err := d.writeHosted(ctx, l, c.api, cfg, text)
	if err != nil {
		return synced{}, err
	}
	if err := d.Store.Write(filepath.Join(l.id, ".env"), dotenv.Render(vars.Vars)); err != nil {
		return synced{}, writeFailed(err)
	}
	d.removeOthers(filesDir, keysOf(vars.Files)...)
	for _, s := range vars.Skipped {
		d.Log.Warn("key shadowed by a shallower folder", "dir", l.dir, "key", s.Key, "folder", s.Folder, "used", s.ShadowedBy)
	}
	if len(values.Unreadable) > 0 {
		d.Log.Warn("keys without read access left out", "dir", l.dir, "count", len(values.Unreadable))
	}
	// envark link and envark status show these in the terminal.
	notices = append(runenv.Warnings(values.UnreadableKeys(), vars.Skipped, i18n.Textf("not written to .env", "未写入 .env")), notices...)
	return synced{vars: len(vars.Vars), notices: notices}, nil
}

// readFailed words a failed read of the linked environment, keeping its
// cause: a refused read ends access, see accessEnded.
func readFailed(err error, cfg *project.Config) error {
	if e := usererr.Server(err, cfg); e != err {
		return e
	}
	if errors.Is(err, creds.ErrNotLoggedIn) {
		return usererr.Wrap(err, "not logged in, or your login is no longer valid; run envark login first", "没有登录或登录已失效：先执行 envark login")
	}
	return usererr.Wrapf(err, "reading environment %s/%s failed: %v", "读取 %s/%s 环境失败：%v", cfg.Project, cfg.Environment, err)
}

func writeFailed(err error) error {
	return usererr.Wrapf(err, "writing the secret files failed: %v", "写入密钥文件失败：%v", err)
}

// composeDir is the store directory the project's secrets_dir links to.
const composeDir = "compose"

// writeSecretsDir writes one file per key for Docker Compose: the text of a
// text value, the content of a file value. Files are rewritten in place, so
// running containers that mounted them see the new values.
func (d *Daemon) writeSecretsDir(l *link, cfg *project.Config, vars runenv.Vars) error {
	dir := d.Store.Path(l.id, composeDir)
	if cfg.SecretsDir == "" {
		if _, err := os.Stat(dir); err == nil {
			return d.Store.WipeDir(filepath.Join(l.id, composeDir))
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	names := make([]string, 0, len(vars.Vars))
	for _, v := range vars.Vars {
		data := []byte(v.Value)
		if f, ok := vars.Files[v.Name]; ok {
			data = f.Content
		}
		if err := d.Store.Rewrite(filepath.Join(l.id, composeDir, v.Name), data); err != nil {
			return err
		}
		names = append(names, v.Name)
	}
	d.removeOthers(dir, names...)
	return nil
}

func keysOf(m map[string]runenv.File) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// removeOthers wipes the entries of dir not named in keep.
func (d *Daemon) removeOthers(dir string, keep ...string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if slices.Contains(keep, e.Name()) {
			continue
		}
		rel, err := filepath.Rel(d.Store.Root(), filepath.Join(dir, e.Name()))
		if err == nil {
			_ = d.Store.WipeDir(rel)
		}
	}
}

// planStreams keeps one change stream per server and organization, for the
// environments linked there.
func (d *Daemon) planStreams() {
	d.mu.Lock()
	defer d.mu.Unlock()
	want := map[streamKey][]string{}
	for _, l := range d.links {
		cfg := l.config()
		k := streamKey{cfg.Server, cfg.Org}
		env := cfg.Project + "/" + cfg.Environment
		if !slices.Contains(want[k], env) {
			want[k] = append(want[k], env)
		}
	}
	for k, s := range d.streams {
		envs := want[k]
		slices.Sort(envs)
		if !slices.Equal(envs, s.envs) {
			s.cancel()
			delete(d.streams, k)
		}
	}
	for k, envs := range want {
		if d.streams[k] != nil {
			continue
		}
		slices.Sort(envs)
		ctx, cancel := context.WithCancel(d.ctx)
		s := &stream{cancel: cancel, envs: envs}
		d.streams[k] = s
		go d.follow(ctx, k, s)
	}
}

// follow keeps the change stream of one organization open, reconnecting
// with backoff and resuming after the last event seen.
func (d *Daemon) follow(ctx context.Context, k streamKey, s *stream) {
	wait := backoffMin
	for ctx.Err() == nil {
		c, err := d.clientFor(k.server, k.org)
		if err == nil {
			started := time.Now()
			// Each connection first says to read everything again
			// (api.ResyncConnected), which catches what changed while the
			// stream was not open, permissions included.
			s.lastID, err = c.api.StreamChanges(ctx, k.org, s.envs, s.lastID, func(ch api.Change) error {
				d.setLive(k, true)
				d.onChange(k, ch)
				return nil
			})
			d.setLive(k, false)
			if accessEnded(err) {
				// The server refuses the stream once the login is revoked or
				// the permission withdrawn: read again, which wipes the files
				// of the projects that can no longer be read.
				d.kickStream(k)
			}
			if time.Since(started) > time.Minute {
				wait = backoffMin // it was a healthy stream the server ended
			}
		}
		if ctx.Err() != nil {
			return
		}
		d.Log.Debug("change stream ended", "server", k.server, "org", k.org, "err", err)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = min(wait*2, backoffMax)
	}
}

// onChange kicks the links an event concerns.
func (d *Daemon) onChange(k streamKey, ch api.Change) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, l := range d.links {
		cfg := l.config()
		if cfg.Server != k.server || cfg.Org != k.org {
			continue
		}
		if ch.Resync != "" {
			kick(l)
			continue
		}
		if cfg.Project != ch.Project || cfg.Environment != ch.Environment {
			continue
		}
		if ch.Deleted || touches(cfg.FolderOrRoot(), ch.Keys) {
			kick(l)
		}
	}
}

// touches reports whether a change names a key inside the folder.
func touches(folder string, keys []api.ChangedKey) bool {
	for _, k := range keys {
		if project.InFolder(folder, k.Folder) {
			return true
		}
	}
	return false
}

func (d *Daemon) kickStream(k streamKey) {
	d.onChange(k, api.Change{Resync: "reconnect"})
}

func (d *Daemon) setLive(k streamKey, live bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, l := range d.links {
		l.mu.Lock()
		if l.cfg.Server == k.server && l.cfg.Org == k.org {
			l.live = live
		}
		l.mu.Unlock()
	}
}
