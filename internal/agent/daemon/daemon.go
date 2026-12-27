// Package daemon is envarkd: it keeps the .env files of linked projects in
// its secret store, points each project's .env link at them, and rewrites
// them within seconds of a change on the server.
//
// Locks are taken in this order: link.syncMu, then Daemon.mu, then link.mu.
package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"

	"github.com/FooFishes/EnvArk/internal/agent/api"
	"github.com/FooFishes/EnvArk/internal/agent/certfiles"
	"github.com/FooFishes/EnvArk/internal/agent/creds"
	"github.com/FooFishes/EnvArk/internal/agent/ipc"
	"github.com/FooFishes/EnvArk/internal/agent/project"
	"github.com/FooFishes/EnvArk/internal/agent/secretstore"
	"github.com/FooFishes/EnvArk/internal/agent/session"
	"github.com/FooFishes/EnvArk/internal/agent/usererr"
)

// Timing of the change stream and of refreshes.
var (
	// debounce gathers the events of one batch of changes into one read.
	debounce = 250 * time.Millisecond
	// refreshEvery reads every linked environment again, in case an event
	// was lost.
	refreshEvery = 15 * time.Minute
	// backoff bounds the wait before reconnecting a broken change stream.
	backoffMin, backoffMax = time.Second, 30 * time.Second
)

// Daemon is a running envarkd.
type Daemon struct {
	Store   *secretstore.Store
	Log     *slog.Logger
	Version string
	// Getenv reads machine-mode variables; os.Getenv by default.
	Getenv func(string) string
	// StatePath is where the linked directories are remembered.
	StatePath string
	// Certs lists the certificates to renew before they expire; nil renews none.
	Certs *certfiles.List
	// NewClient builds the client for a server; tests replace it.
	NewClient func(server string, auth api.TokenSource) *api.Client
	// SymlinksAllowed reports whether .env links can be made.
	SymlinksAllowed func() error

	mu      sync.Mutex
	links   map[string]*link // by project directory
	clients map[string]*client
	streams map[streamKey]*stream
	locked  bool
	ctx     context.Context
}

type client struct {
	api  *api.Client
	kind creds.Kind
}

// link is one linked project directory.
type link struct {
	dir  string
	id   string
	kick chan struct{}
	done chan struct{}

	// syncMu lets one read of the environment run at a time.
	syncMu sync.Mutex

	mu       sync.Mutex
	cfg      *project.Config
	keys     int
	syncedAt time.Time
	err      error
	live     bool
	// hosted is what was written for each hosted certificate, by path.
	hosted  map[string]hostedWritten
	notices []i18n.Text
}

func (l *link) config() *project.Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

type streamKey struct{ server, org string }

type stream struct {
	cancel context.CancelFunc
	envs   []string
	lastID string
}

// linkID names a project's directory in the store.
func linkID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:8])
}

// start prepares the daemon and restores the links of the last run.
func (d *Daemon) start(ctx context.Context) {
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
	if d.NewClient == nil {
		d.NewClient = api.New
	}
	if d.SymlinksAllowed == nil {
		d.SymlinksAllowed = secretstore.SymlinksAllowed
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	d.links = map[string]*link{}
	d.clients = map[string]*client{}
	d.streams = map[streamKey]*stream{}
	d.ctx = ctx
	// Files left by an envarkd that was killed are wiped; linked projects
	// are written again below.
	if err := d.Store.WipeAll(); err != nil {
		d.Log.Warn("wiping files of an earlier run", "err", err)
	}
	for _, dir := range d.loadState() {
		if _, err := d.link(ctx, dir); err != nil {
			d.Log.Warn("linked project not restored", "dir", dir, "err", err)
		}
	}
	go d.refreshLoop(ctx)
	go d.hostedLoop(ctx)
	if d.Certs != nil {
		go d.renewLoop(ctx)
	}
}

// Run serves until ctx is done, then wipes the store.
func (d *Daemon) Run(ctx context.Context) error {
	ln, err := ipc.Listen()
	if err != nil {
		return err
	}
	defer ln.Close()
	d.start(ctx)
	go func() {
		if err := session.Watch(ctx, d.onSession); err != nil {
			d.Log.Warn("session notifications unavailable", "err", err)
		}
	}()
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	d.Log.Info("envarkd started", "store", d.Store.Root(), "pid", os.Getpid())
	err = ipc.Serve(ctx, ln, d.handle)
	d.stop()
	return err
}

// stop ends the streams and wipes the store.
func (d *Daemon) stop() {
	d.mu.Lock()
	for _, s := range d.streams {
		s.cancel()
	}
	d.mu.Unlock()
	if err := d.Store.Close(); err != nil {
		d.Log.Error("wiping the secret store", "err", err)
	}
	d.Log.Info("envarkd stopped; secret files wiped")
}

// handle answers envark.
func (d *Daemon) handle(ctx context.Context, req ipc.Request) ipc.Response {
	lang := i18n.Current()
	if l, ok := i18n.Parse(req.Lang); ok {
		lang = l
	}
	switch req.Op {
	case ipc.OpStatus:
		return d.status(lang)
	case ipc.OpLink, ipc.OpSync:
		dir, err := filepath.Abs(req.Dir)
		if err != nil || req.Dir == "" {
			return ipc.Response{Code: ipc.CodeBadRequest, Error: i18n.In(lang, "no project directory given", "没有给出项目目录")}
		}
		l, err := d.link(ctx, dir)
		if err != nil {
			return failure(err, lang)
		}
		d.saveState()
		res := d.status(lang)
		res.Links = slices.DeleteFunc(res.Links, func(s ipc.LinkStatus) bool { return s.Dir != l.dir })
		return res
	case ipc.OpUnlink:
		dir, err := filepath.Abs(req.Dir)
		if err != nil || req.Dir == "" {
			return ipc.Response{Code: ipc.CodeBadRequest, Error: i18n.In(lang, "no project directory given", "没有给出项目目录")}
		}
		if !d.unlink(dir) {
			return ipc.Response{Code: ipc.CodeNotLinked, Error: i18n.In(lang, "envarkd is not managing a .env in "+dir, dir+" 的 .env 没有由 envarkd 托管")}
		}
		d.saveState()
		return ipc.Response{OK: true}
	}
	return ipc.Response{Code: ipc.CodeBadRequest, Error: i18n.In(lang,
		"envarkd doesn't know the request "+req.Op+"; envark and envarkd may be different versions",
		"envarkd 不认识这个请求："+req.Op+"，envark 与 envarkd 的版本可能不一致")}
}

func failure(err error, lang i18n.Lang) ipc.Response {
	switch {
	case errors.Is(err, secretstore.ErrDevModeOff):
		return ipc.Response{Code: ipc.CodeDevModeRequired, Error: i18n.Render(err, lang)}
	case errors.Is(err, creds.ErrNotLoggedIn), api.Status(err) == 401:
		return ipc.Response{Code: ipc.CodeNotLoggedIn, Error: i18n.Render(err, lang)}
	}
	return ipc.Response{Code: ipc.CodeFailed, Error: i18n.Render(err, lang)}
}

func (d *Daemon) status(lang i18n.Lang) ipc.Response {
	d.mu.Lock()
	defer d.mu.Unlock()
	res := ipc.Response{OK: true, Daemon: &ipc.DaemonInfo{
		Version: d.Version, PID: os.Getpid(), Store: d.Store.Root(), Locked: d.locked,
	}}
	for _, l := range d.links {
		l.mu.Lock()
		s := ipc.LinkStatus{
			Dir: l.dir, Server: l.cfg.Server, Org: l.cfg.Org, Project: l.cfg.Project,
			Environment: l.cfg.Environment, Folder: l.cfg.FolderOrRoot(),
			EnvFile: filepath.Join(l.dir, filepath.FromSlash(l.cfg.EnvFileOrDefault())),
			Target:  d.Store.Path(l.id, ".env"), Keys: l.keys, Live: l.live,
		}
		for _, n := range l.notices {
			s.Notices = append(s.Notices, n.In(lang))
		}
		if l.cfg.SecretsDir != "" {
			s.SecretsDir = filepath.Join(l.dir, filepath.FromSlash(l.cfg.SecretsDir))
			s.SecretsTarget = d.Store.Path(l.id, composeDir)
		}
		if c := d.clients[l.cfg.Server]; c != nil {
			s.Credentials = c.kind.In(lang)
		}
		if !l.syncedAt.IsZero() {
			at := l.syncedAt
			s.SyncedAt = &at
		}
		if l.err != nil {
			s.Error = i18n.Render(l.err, lang)
		}
		l.mu.Unlock()
		res.Links = append(res.Links, s)
	}
	slices.SortFunc(res.Links, func(a, b ipc.LinkStatus) int { return strings.Compare(a.Dir, b.Dir) })
	return res
}

// clientFor returns the client of a server, signing with machine-mode
// variables when envarkd was started with them, else with the keychain login.
func (d *Daemon) clientFor(server, org string) (*client, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.clients[server]; c != nil {
		return c, nil
	}
	c := d.NewClient(server, nil)
	src, kind, ok, err := creds.Machine(d.Getenv, c, org)
	if err != nil {
		return nil, err
	}
	if !ok {
		src, kind = &creds.KeychainToken{Server: server}, creds.KindLogin
	}
	c.Auth = src
	cl := &client{api: c, kind: kind}
	d.clients[server] = cl
	return cl, nil
}

// link links a project directory, or reads it again when already linked.
func (d *Daemon) link(ctx context.Context, dir string) (*link, error) {
	cfg, err := project.Load(dir)
	if err != nil {
		return nil, err
	}
	if err := d.SymlinksAllowed(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	l := d.links[dir]
	fresh := l == nil
	var prev *project.Config
	if fresh {
		l = &link{dir: dir, id: linkID(dir), cfg: cfg, kick: make(chan struct{}, 1), done: make(chan struct{})}
	} else {
		l.mu.Lock()
		prev, l.cfg = l.cfg, cfg
		l.mu.Unlock()
	}
	d.mu.Unlock()

	err = d.sync(ctx, l)
	if err == nil {
		err = d.placeLinks(l)
	}
	if err != nil {
		// envark link puts .envark.yaml back as it was: a new project leaves
		// no link behind, a linked one goes on with its earlier binding.
		if fresh {
			d.removeLinks(l)
			l.syncMu.Lock()
			_ = d.Store.WipeDir(l.id)
			l.syncMu.Unlock()
		} else {
			l.mu.Lock()
			l.cfg = prev
			l.mu.Unlock()
			kick(l)
		}
		return nil, err
	}
	d.mu.Lock()
	if fresh {
		d.links[dir] = l
		go d.watch(l)
	}
	d.mu.Unlock()
	d.planStreams()
	return l, nil
}

// placeLinks points the project's .env and certificate paths at the store.
func (d *Daemon) placeLinks(l *link) error {
	cfg := l.config()
	envLink := filepath.Join(l.dir, filepath.FromSlash(cfg.EnvFileOrDefault()))
	if err := secretstore.Link(d.Store.Path(l.id, ".env"), envLink); err != nil {
		return linkFailed(err, envLink)
	}
	for _, ce := range cfg.Certs {
		target, err := d.certTarget(l, ce)
		if err != nil {
			return err
		}
		p := filepath.Join(l.dir, filepath.FromSlash(ce.Path))
		if err := secretstore.Link(target, p); err != nil {
			return linkFailed(err, p)
		}
	}
	if cfg.SecretsDir != "" {
		p := filepath.Join(l.dir, filepath.FromSlash(cfg.SecretsDir))
		if err := secretstore.Link(d.Store.Path(l.id, composeDir), p); err != nil {
			return linkFailed(err, p)
		}
	}
	return nil
}

// linkFailed words a link that could not be made in the project directory.
func linkFailed(err error, path string) error {
	if errors.Is(err, secretstore.ErrFileInTheWay) {
		return usererr.Wrapf(err, "a regular file is in the way and envarkd won't overwrite it: %s. Move it, then run envark link again", "项目中已有同名的普通文件，envarkd 不会覆盖它：%s。移走该文件后重新执行 envark link", path)
	}
	if errors.Is(err, secretstore.ErrDevModeOff) {
		return err
	}
	return usererr.Wrapf(err, "can't create the link %s in the project directory: %v", "无法在项目目录创建软链接 %s：%v", path, err)
}

// certFile is the stored file of a file value.
func (d *Daemon) certFile(l *link, key string) (string, error) {
	dir := d.Store.Path(l.id, "files", key)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		cfg := l.config()
		return "", i18n.Errorf("%s, listed under certs in .envark.yaml, is not in environment %s/%s or is not a file value you can read", ".envark.yaml 中 certs 的 %s 不在 %s/%s 环境中，或不是可以读取的文件类型的值", key, cfg.Project, cfg.Environment)
	}
	return filepath.Join(dir, entries[0].Name()), nil
}

func (d *Daemon) unlink(dir string) bool {
	d.mu.Lock()
	l := d.links[dir]
	delete(d.links, dir)
	d.mu.Unlock()
	if l == nil {
		return false
	}
	close(l.done)
	d.removeLinks(l)
	l.syncMu.Lock() // let a running read finish before wiping
	if err := d.Store.WipeDir(l.id); err != nil {
		d.Log.Warn("wiping an unlinked project", "dir", dir, "err", err)
	}
	l.syncMu.Unlock()
	d.planStreams()
	return true
}

// removeLinks removes the links placeLinks made in the project directory.
func (d *Daemon) removeLinks(l *link) {
	cfg := l.config()
	_ = secretstore.Unlink(filepath.Join(l.dir, filepath.FromSlash(cfg.EnvFileOrDefault())), d.Store.Path(l.id, ".env"))
	for _, ce := range cfg.Certs {
		if target, err := d.certTarget(l, ce); err == nil {
			_ = secretstore.Unlink(filepath.Join(l.dir, filepath.FromSlash(ce.Path)), target)
		}
	}
	if cfg.SecretsDir != "" {
		_ = secretstore.Unlink(filepath.Join(l.dir, filepath.FromSlash(cfg.SecretsDir)), d.Store.Path(l.id, composeDir))
	}
}

// onSession wipes the files when the user leaves and rewrites them on return.
func (d *Daemon) onSession(e session.Event) {
	d.Log.Info("session", "event", e.String())
	switch e {
	case session.Locked, session.Ending:
		d.mu.Lock()
		d.locked = true
		d.mu.Unlock()
		if err := d.Store.WipeAll(); err != nil {
			d.Log.Error("wiping on lock", "err", err)
		}
	case session.Unlocked:
		d.mu.Lock()
		d.locked = false
		d.mu.Unlock()
		d.kickAll()
	}
}

func (d *Daemon) isLocked() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.locked
}

func (d *Daemon) kickAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, l := range d.links {
		kick(l)
	}
}

func kick(l *link) {
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// watch rereads a link each time it is kicked, gathering bursts of events.
func (d *Daemon) watch(l *link) {
	for {
		select {
		case <-l.done:
			return
		case <-l.kick:
		}
		t := time.NewTimer(debounce)
	gather:
		for {
			select {
			case <-l.done:
				t.Stop()
				return
			case <-l.kick:
			case <-t.C:
				break gather
			}
		}
		if d.isLocked() {
			continue
		}
		if err := d.sync(d.ctx, l); err != nil {
			d.Log.Warn("sync failed", "dir", l.dir, "err", err)
			// A revoked login, a lost permission or a deleted environment
			// ends access: the old values do not stay behind.
			if accessEnded(err) {
				l.syncMu.Lock()
				_ = d.Store.WipeDir(l.id)
				l.syncMu.Unlock()
				d.Log.Warn("files wiped: access ended", "dir", l.dir, "status", api.Status(err))
			}
			continue
		}
		if err := d.placeLinks(l); err != nil {
			d.Log.Warn("placing links failed", "dir", l.dir, "err", err)
		}
	}
}

// accessEnded reports whether err means the credentials may no longer read
// the environment: the login was revoked or logged out (also when the
// keychain no longer holds it), the permission was withdrawn, or the
// environment is gone.
func accessEnded(err error) bool {
	switch api.Status(err) {
	case 401, 403, 404:
		return true
	}
	return errors.Is(err, creds.ErrNotLoggedIn)
}

func (d *Daemon) refreshLoop(ctx context.Context) {
	t := time.NewTicker(refreshEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.kickAll()
		}
	}
}

// renewEvery is how often envarkd looks for certificates to renew.
var renewEvery = time.Hour

// renewLoop renews issued certificates once less than 30% of their validity
// is left, at start and then every renewEvery.
func (d *Daemon) renewLoop(ctx context.Context) {
	t := time.NewTicker(renewEvery)
	defer t.Stop()
	for {
		d.renewDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *Daemon) renewDue(ctx context.Context) {
	results, err := certfiles.RenewDue(ctx, d.Certs, time.Now(), func(server, org string) (*api.Client, error) {
		c, err := d.clientFor(server, org)
		if err != nil {
			return nil, err
		}
		return c.api, nil
	})
	if err != nil {
		d.Log.Warn("reading certificates to renew", "err", err)
		return
	}
	for _, r := range results {
		if r.Err != nil {
			d.Log.Warn("certificate renewal failed", "cert", r.Cert, "err", r.Err)
		} else {
			d.Log.Info("certificate renewed", "cert", r.Cert)
		}
	}
}

// State file

type state struct {
	Links []string `json:"links"`
}

func (d *Daemon) loadState() []string {
	if d.StatePath == "" {
		return nil
	}
	data, err := os.ReadFile(d.StatePath)
	if err != nil {
		return nil
	}
	var s state
	if json.Unmarshal(data, &s) != nil {
		return nil
	}
	return s.Links
}

func (d *Daemon) saveState() {
	if d.StatePath == "" {
		return
	}
	d.mu.Lock()
	s := state{Links: []string{}}
	for dir := range d.links {
		s.Links = append(s.Links, dir)
	}
	d.mu.Unlock()
	slices.Sort(s.Links)
	data, _ := json.MarshalIndent(s, "", "  ")
	if err := os.MkdirAll(filepath.Dir(d.StatePath), 0o700); err == nil {
		err = os.WriteFile(d.StatePath, data, 0o600)
		if err == nil {
			return
		}
	}
	d.Log.Warn("saving linked projects failed", "path", d.StatePath)
}
