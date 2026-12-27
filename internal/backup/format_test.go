package backup

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/i18n"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// fixture is an instance root key with its recovery kit.
type fixture struct {
	root crypto.Key
	kit  Kit
	h    Header
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root, recovery := crypto.NewKey(), crypto.NewKey()
	kit, err := ParseKit(instance.RecoveryKitText(i18n.English, crypto.Fingerprint(root), recovery, time.Now()))
	if err != nil {
		t.Fatalf("parse kit: %v", err)
	}
	return fixture{root: root, kit: kit, h: Header{
		SchemaVersion: 3, ServerVersion: "v1.0.0", CreatedAt: time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC),
		Fingerprint:   crypto.Fingerprint(root),
		RootKeyEscrow: crypto.Seal(recovery, root[:], instance.EscrowAAD),
		RootKeyCheck:  seal.CheckValue(root),
		Tables:        []TableInfo{{Name: "users", Rows: 2}, {Name: "orgs", Rows: 0}},
	}}
}

type table struct {
	name    string
	columns []string
	rows    []string
}

func encode(t *testing.T, f fixture, tables []table) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, f.h, f.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range tables {
		if err := w.Table(tb.name, tb.columns); err != nil {
			t.Fatal(err)
		}
		for _, r := range tb.rows {
			if err := w.Row([]byte(r)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decode(t *testing.T, f fixture, data []byte, ids ...age.Identity) []table {
	t.Helper()
	r, err := Open(bytes.NewReader(data), ids)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	root, err := r.Unlock(f.kit)
	if err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if !root.Equal(f.root) {
		t.Fatal("unlock returned another root key")
	}
	body, err := r.Body(root)
	if err != nil {
		t.Fatalf("body: %v", err)
	}
	var out []table
	for {
		rec, err := body.Next()
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		switch rec.Kind {
		case 'T':
			out = append(out, table{name: rec.Section.Name, columns: rec.Section.Columns})
		case 'R':
			out[len(out)-1].rows = append(out[len(out)-1].rows, string(rec.Row))
		case 'E':
			if _, err := body.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("after end: %v, want EOF", err)
			}
			return out
		}
	}
}

var sample = []table{
	{name: "users", columns: []string{"id", "username", "totp_secret"}, rows: []string{
		`{"id":"0193","username":"alice","totp_secret":"\\x0a0b"}`,
		"{\"id\": \"0194\",\n \"username\": \"bob\", \"totp_secret\": null}",
	}},
	{name: "orgs", columns: []string{"id", "name"}},
}

func TestSnapshotRoundTrip(t *testing.T) {
	f := newFixture(t)
	data := encode(t, f, sample)

	r, err := Open(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := r.Header()
	if h.Format != FormatVersion || h.SchemaVersion != 3 || h.ServerVersion != "v1.0.0" || h.Fingerprint != f.h.Fingerprint || h.TotalRows() != 2 {
		t.Fatalf("header = %+v", h)
	}
	if !h.CreatedAt.Equal(f.h.CreatedAt) {
		t.Fatalf("created at = %v", h.CreatedAt)
	}

	got := decode(t, f, data)
	if len(got) != 2 || got[0].name != "users" || got[1].name != "orgs" || len(got[1].rows) != 0 {
		t.Fatalf("tables = %+v", got)
	}
	if strings.Join(got[0].columns, ",") != "id,username,totp_secret" {
		t.Fatalf("columns = %v", got[0].columns)
	}
	if got[0].rows[0] != sample[0].rows[0] {
		t.Fatalf("row 0 = %s", got[0].rows[0])
	}
	// A row with a newline is compacted onto one line.
	if got[0].rows[1] != `{"id":"0194","username":"bob","totp_secret":null}` {
		t.Fatalf("row 1 = %s", got[0].rows[1])
	}
	// The body is encrypted: no row text is visible in the file.
	if bytes.Contains(data, []byte("alice")) {
		t.Fatal("row data stored in plaintext")
	}
}

func TestSnapshotTamperedHeaderRejected(t *testing.T) {
	f := newFixture(t)
	data := encode(t, f, sample)
	tampered := bytes.Replace(data, []byte(`"schema_version":3`), []byte(`"schema_version":2`), 1)
	r, err := Open(bytes.NewReader(tampered), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, err := r.Unlock(f.kit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Body(root); !errors.Is(err, ErrSnapshotCorrupt) {
		t.Fatalf("body of a tampered snapshot: %v, want ErrSnapshotCorrupt", err)
	}
}

func TestSnapshotFormatChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		data string
		want error
	}{
		"not a snapshot": {"hello world\n", ErrSnapshotInvalid},
		"newer format":   {"envark-snapshot 2\n{}\n", ErrSnapshotTooNew},
		"bad header":     {"envark-snapshot 1\nnot json\n", ErrSnapshotInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(strings.NewReader(tc.data), nil); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSnapshotTruncatedBody(t *testing.T) {
	f := newFixture(t)
	data := encode(t, f, sample)
	r, err := Open(bytes.NewReader(data[:len(data)-20]), nil)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := r.Unlock(f.kit)
	body, err := r.Body(root)
	if err != nil {
		// A small body is one chunk, authenticated when the body opens.
		if !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("err = %v, want ErrSnapshotCorrupt", err)
		}
		return
	}
	for {
		rec, err := body.Next()
		if err != nil {
			if !errors.Is(err, ErrSnapshotCorrupt) {
				t.Fatalf("err = %v, want ErrSnapshotCorrupt", err)
			}
			return
		}
		if rec.Kind == 'E' {
			t.Fatal("truncated snapshot read to the end")
		}
	}
}

func TestKitMismatchRejected(t *testing.T) {
	f := newFixture(t)
	data := encode(t, f, sample)
	other := newFixture(t)

	wrongFingerprint := f.kit
	wrongFingerprint.Fingerprint = other.kit.Fingerprint
	wrongCode := f.kit
	wrongCode.Recovery = other.kit.Recovery

	for name, kit := range map[string]Kit{"other instance": other.kit, "fingerprint": wrongFingerprint, "recovery code": wrongCode} {
		t.Run(name, func(t *testing.T) {
			r, err := Open(bytes.NewReader(data), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Unlock(kit); !errors.Is(err, ErrKitMismatch) {
				t.Fatalf("err = %v, want ErrKitMismatch", err)
			}
		})
	}
}

func TestParseKit(t *testing.T) {
	root, recovery := crypto.NewKey(), crypto.NewKey()
	for _, l := range []i18n.Lang{i18n.English, i18n.Chinese} {
		text := instance.RecoveryKitText(l, crypto.Fingerprint(root), recovery, time.Now())
		kit, err := ParseKit(strings.ReplaceAll(text, "\n", "\r\n"))
		if err != nil {
			t.Fatalf("%s kit: %v", l, err)
		}
		if kit.Fingerprint != crypto.Fingerprint(root) || !kit.Recovery.Equal(recovery) {
			t.Fatalf("%s kit = %+v", l, kit)
		}
	}
	for _, bad := range []string{"", "hello", "实例指纹  SHA256:00\n根密钥恢复码  not-a-code\n"} {
		if _, err := ParseKit(bad); !errors.Is(err, ErrKitInvalid) {
			t.Fatalf("ParseKit(%q) err = %v, want ErrKitInvalid", bad, err)
		}
	}
}

func encryptTo(t *testing.T, data []byte, publicKey string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := EncryptTo(&buf, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBackupKeyRoundTrip(t *testing.T) {
	f := newFixture(t)
	plain := encode(t, f, sample)

	x, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	pq, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]struct{ public, private string }{
		"x25519":       {x.Recipient().String(), x.String()},
		"post-quantum": {pq.Recipient().String(), pq.String()},
	} {
		t.Run(name, func(t *testing.T) {
			sealed := encryptTo(t, plain, key.public)
			if !IsEncrypted(sealed) || bytes.Contains(sealed, []byte(f.h.Fingerprint)) {
				t.Fatal("snapshot not encrypted to the backup public key")
			}
			ids, err := ParsePrivateKey("# backup key\n" + key.private + "\n")
			if err != nil {
				t.Fatal(err)
			}
			got := decode(t, f, sealed, ids...)
			if len(got) != 2 || len(got[0].rows) != 2 {
				t.Fatalf("tables = %+v", got)
			}
		})
	}
}

func TestBackupKeyRequiredAndMismatch(t *testing.T) {
	f := newFixture(t)
	owner, _ := age.GenerateX25519Identity()
	stranger, _ := age.GenerateX25519Identity()
	sealed := encryptTo(t, encode(t, f, sample), owner.Recipient().String())

	if _, err := Open(bytes.NewReader(sealed), nil); !errors.Is(err, ErrBackupKeyRequired) {
		t.Fatalf("without key: %v, want ErrBackupKeyRequired", err)
	}
	if _, err := Open(bytes.NewReader(sealed), []age.Identity{stranger}); !errors.Is(err, ErrBackupKeyMismatch) {
		t.Fatalf("other key: %v, want ErrBackupKeyMismatch", err)
	}
	if _, err := ParsePrivateKey("AGE-SECRET-KEY-1NOTAKEY"); !errors.Is(err, ErrBackupKeyInvalid) {
		t.Fatalf("bad private key: %v, want ErrBackupKeyInvalid", err)
	}
	if _, err := ParsePublicKey("ssh-ed25519 AAAA"); err == nil {
		t.Fatal("accepted a public key that is not age")
	}
}

func TestDependencyOrder(t *testing.T) {
	deps := map[string][]string{
		"secrets":      {"environments", "folders", "secrets"},
		"folders":      {"environments"},
		"projects":     {"orgs"},
		"environments": {"projects"},
		"orgs":         nil,
		"audit":        {"orgs"},
	}
	names := []string{"secrets", "folders", "projects", "environments", "orgs", "audit"}
	got, err := dependencyOrder(names, func(n string) []string { return deps[n] })
	if err != nil {
		t.Fatal(err)
	}
	if want := "orgs,projects,audit,environments,folders,secrets"; strings.Join(got, ",") != want {
		t.Fatalf("order = %v, want %s", got, want)
	}
	cycle := map[string][]string{"a": {"b"}, "b": {"a"}}
	if _, err := dependencyOrder([]string{"a", "b"}, func(n string) []string { return cycle[n] }); err == nil {
		t.Fatal("cycle accepted")
	}
}
