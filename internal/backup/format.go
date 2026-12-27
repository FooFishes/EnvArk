// Package backup takes encrypted snapshots of the instance, pushes them to
// storage targets on a schedule, and restores a snapshot on a new instance.
//
// A snapshot file is a logical export of every table, independent of the
// PostgreSQL version:
//
//	envark-snapshot 1\n          magic and format version
//	{header JSON}\n              plaintext: versions, fingerprint, root key escrow, row counts
//	age(root recipient,          the body, encrypted to a file key wrapped by the
//	    gzip(records))           root key and bound to the two lines above
//
// Records are lines of a one-letter tag followed by JSON: T starts a table,
// R is one row (the row as a JSON object), E ends the body with the totals.
// Data that the root key already protects stays encrypted inside the rows, so
// a snapshot is useless without the recovery kit that escrows the root key.
//
// When a backup public key is set, the whole file is additionally encrypted
// to it with age; the server never holds the matching private key.
package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/FooFishes/EnvArk/internal/crypto"
	"github.com/FooFishes/EnvArk/internal/instance"
	"github.com/FooFishes/EnvArk/internal/seal"
)

// FormatVersion is the version of the snapshot container written by this
// server. Readers accept this version and every older one.
const FormatVersion = 1

const (
	magicPrefix  = "envark-snapshot "
	ageMagic     = "age-encryption.org/v1\n"
	maxHeaderLen = 1 << 20
	// maxRecordLen bounds one row; file values are stored encrypted and hex
	// encoded, so this leaves room for large files.
	maxRecordLen   = 64 << 20
	rootStanzaType = "envark-root"
)

// Errors returned while reading a snapshot. Each one maps to an API code.
var (
	ErrSnapshotInvalid    = errors.New("backup: not an EnvArk snapshot")
	ErrSnapshotTooNew     = errors.New("backup: snapshot written by a newer EnvArk")
	ErrSnapshotCorrupt    = errors.New("backup: snapshot is damaged")
	ErrBackupKeyRequired  = errors.New("backup: snapshot is encrypted to a backup public key")
	ErrBackupKeyMismatch  = errors.New("backup: backup private key does not match the snapshot")
	ErrBackupKeyInvalid   = errors.New("backup: backup private key is not an age secret key")
	ErrKitInvalid         = errors.New("backup: not an EnvArk recovery kit")
	ErrKitMismatch        = errors.New("backup: recovery kit does not belong to the snapshot")
	ErrIncompatibleSchema = errors.New("backup: snapshot does not match the database schema")
)

// Header describes a snapshot. It is stored in plaintext before the
// encrypted body and authenticated by it.
type Header struct {
	Format        int       `json:"format"`
	SchemaVersion int64     `json:"schema_version"`
	ServerVersion string    `json:"server_version"`
	CreatedAt     time.Time `json:"created_at"`
	// Fingerprint identifies the source instance; the recovery kit prints the same value.
	Fingerprint string `json:"fingerprint"`
	// RootKeyEscrow is the root key sealed with the recovery code of the kit.
	RootKeyEscrow []byte `json:"root_key_escrow"`
	// RootKeyCheck proves a recovered root key is the right one.
	RootKeyCheck []byte      `json:"root_key_check"`
	Tables       []TableInfo `json:"tables"`
}

// TableInfo counts the rows of one table, for progress reporting.
type TableInfo struct {
	Name string `json:"name"`
	Rows int64  `json:"rows"`
}

// TotalRows is the number of rows in the snapshot.
func (h Header) TotalRows() int64 {
	var n int64
	for _, t := range h.Tables {
		n += t.Rows
	}
	return n
}

// Section starts the rows of one table.
type Section struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
}

type trailer struct {
	Tables int   `json:"tables"`
	Rows   int64 `json:"rows"`
}

// fileKeyAAD binds the body's file key to the magic line and header.
func fileKeyAAD(prelude []byte) []byte {
	sum := sha256.Sum256(prelude)
	return []byte("envark/snapshot-file-key/v1:" + hex.EncodeToString(sum[:]))
}

// rootRecipient wraps the age file key of the body with the root key.
type rootRecipient struct {
	root crypto.Key
	aad  []byte
}

func (r *rootRecipient) Wrap(fileKey []byte) ([]*age.Stanza, error) {
	return []*age.Stanza{{Type: rootStanzaType, Body: crypto.Seal(r.root, fileKey, r.aad)}}, nil
}

// rootIdentity unwraps the file key written by rootRecipient.
type rootIdentity rootRecipient

func (r *rootIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	for _, s := range stanzas {
		if s.Type != rootStanzaType {
			continue
		}
		key, err := crypto.Open(r.root, s.Body, r.aad)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", age.ErrIncorrectIdentity, err)
		}
		return key, nil
	}
	return nil, age.ErrIncorrectIdentity
}

// Writer encodes a snapshot.
type Writer struct {
	enc    io.WriteCloser
	gz     *gzip.Writer
	buf    *bufio.Writer
	tables int
	rows   int64
}

// NewWriter writes the magic line and header to dst and starts the body,
// encrypted to root. Close must be called to finish the file.
func NewWriter(dst io.Writer, h Header, root crypto.Key) (*Writer, error) {
	h.Format = FormatVersion
	hb, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	prelude := fmt.Appendf(nil, "%s%d\n", magicPrefix, FormatVersion)
	prelude = append(append(prelude, hb...), '\n')
	if _, err := dst.Write(prelude); err != nil {
		return nil, err
	}
	enc, err := age.Encrypt(dst, &rootRecipient{root: root, aad: fileKeyAAD(prelude)})
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(enc)
	return &Writer{enc: enc, gz: gz, buf: bufio.NewWriterSize(gz, 64<<10)}, nil
}

func (w *Writer) record(tag byte, body []byte) error {
	if err := w.buf.WriteByte(tag); err != nil {
		return err
	}
	if _, err := w.buf.Write(body); err != nil {
		return err
	}
	return w.buf.WriteByte('\n')
}

// Table starts the rows of a table.
func (w *Writer) Table(name string, columns []string) error {
	b, err := json.Marshal(Section{Name: name, Columns: columns})
	if err != nil {
		return err
	}
	w.tables++
	return w.record('T', b)
}

// Row writes one row, a JSON object keyed by column name.
func (w *Writer) Row(obj []byte) error {
	if bytes.IndexByte(obj, '\n') >= 0 {
		var c bytes.Buffer
		if err := json.Compact(&c, obj); err != nil {
			return err
		}
		obj = c.Bytes()
	}
	w.rows++
	return w.record('R', obj)
}

// Close writes the trailer and finishes the encrypted body.
func (w *Writer) Close() error {
	b, _ := json.Marshal(trailer{Tables: w.tables, Rows: w.rows})
	if err := w.record('E', b); err != nil {
		return err
	}
	if err := w.buf.Flush(); err != nil {
		return err
	}
	if err := w.gz.Close(); err != nil {
		return err
	}
	return w.enc.Close()
}

// EncryptTo wraps dst so that everything written is encrypted to the backup
// public key. Close the result before closing dst.
func EncryptTo(dst io.Writer, publicKey string) (io.WriteCloser, error) {
	r, err := ParsePublicKey(publicKey)
	if err != nil {
		return nil, err
	}
	return age.Encrypt(dst, r)
}

// ParsePublicKey accepts an age public key: a post-quantum age1pq1… key or
// a classic X25519 age1… key.
func ParsePublicKey(s string) (age.Recipient, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "age1pq1") {
		return age.ParseHybridRecipient(s)
	}
	return age.ParseX25519Recipient(s)
}

// ParsePrivateKey reads backup private keys in the format of age key files.
func ParsePrivateKey(s string) ([]age.Identity, error) {
	ids, err := age.ParseIdentities(strings.NewReader(s))
	if err != nil || len(ids) == 0 {
		return nil, ErrBackupKeyInvalid
	}
	return ids, nil
}

// Reader decodes a snapshot.
type Reader struct {
	header  Header
	prelude []byte
	rest    *bufio.Reader
}

// IsEncrypted reports whether a snapshot file starts with an age header, that
// is, it was additionally encrypted to a backup public key.
func IsEncrypted(prefix []byte) bool { return bytes.HasPrefix(prefix, []byte(ageMagic)) }

// Open reads the magic line and header of a snapshot. Snapshots encrypted
// to a backup public key need the matching private key in identities.
func Open(src io.Reader, identities []age.Identity) (*Reader, error) {
	br := bufio.NewReaderSize(src, 64<<10)
	peek, _ := br.Peek(len(ageMagic))
	if IsEncrypted(peek) {
		if len(identities) == 0 {
			return nil, ErrBackupKeyRequired
		}
		dec, err := age.Decrypt(br, identities...)
		if err != nil {
			var miss *age.NoIdentityMatchError
			if errors.As(err, &miss) || errors.Is(err, age.ErrIncorrectIdentity) {
				return nil, ErrBackupKeyMismatch
			}
			return nil, fmt.Errorf("%w: %v", ErrSnapshotInvalid, err)
		}
		br = bufio.NewReaderSize(dec, 64<<10)
	}
	magic, err := readLine(br, 64)
	if err != nil || !bytes.HasPrefix(magic, []byte(magicPrefix)) {
		return nil, ErrSnapshotInvalid
	}
	version, err := strconv.Atoi(string(magic[len(magicPrefix):]))
	if err != nil || version < 1 {
		return nil, ErrSnapshotInvalid
	}
	if version > FormatVersion {
		return nil, ErrSnapshotTooNew
	}
	hb, err := readLine(br, maxHeaderLen)
	if err != nil {
		return nil, ErrSnapshotInvalid
	}
	r := &Reader{rest: br}
	if err := json.Unmarshal(hb, &r.header); err != nil || r.header.Fingerprint == "" {
		return nil, ErrSnapshotInvalid
	}
	r.prelude = make([]byte, 0, len(magic)+len(hb)+2)
	r.prelude = append(append(append(append(r.prelude, magic...), '\n'), hb...), '\n')
	return r, nil
}

// Header returns the snapshot header. It is authenticated only once Body succeeds.
func (r *Reader) Header() Header { return r.header }

// Unlock checks the recovery kit against the snapshot and returns the root
// key of the instance the snapshot came from.
func (r *Reader) Unlock(kit Kit) (crypto.Key, error) {
	// A recovery code entered without its kit carries no fingerprint; the
	// escrow then tells whether it belongs to the snapshot.
	if kit.Fingerprint != "" && normalizeFingerprint(kit.Fingerprint) != normalizeFingerprint(r.header.Fingerprint) {
		return crypto.Key{}, ErrKitMismatch
	}
	root, err := crypto.Unwrap(kit.Recovery, r.header.RootKeyEscrow, instance.EscrowAAD)
	if err != nil || !seal.VerifyCheckValue(root, r.header.RootKeyCheck) {
		return crypto.Key{}, ErrKitMismatch
	}
	return root, nil
}

// Body opens the encrypted records with the root key returned by Unlock.
func (r *Reader) Body(root crypto.Key) (*Body, error) {
	dec, err := age.Decrypt(r.rest, (*rootIdentity)(&rootRecipient{root: root, aad: fileKeyAAD(r.prelude)}))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	return &Body{br: bufio.NewReaderSize(gz, 64<<10)}, nil
}

// Record is one line of the body.
type Record struct {
	// Kind is 'T' (Section set), 'R' (Row set) or 'E' (end of body).
	Kind    byte
	Section Section
	Row     []byte
}

// Body iterates over the records of a snapshot.
type Body struct {
	br      *bufio.Reader
	peeked  *Record
	tables  int
	rows    int64
	trailer *trailer
}

// Peek returns the next record without consuming it.
func (b *Body) Peek() (Record, error) {
	if b.peeked != nil {
		return *b.peeked, nil
	}
	rec, err := b.read()
	if err != nil {
		return Record{}, err
	}
	b.peeked = &rec
	return rec, nil
}

// Next returns and consumes the next record. After the 'E' record it returns io.EOF.
func (b *Body) Next() (Record, error) {
	rec, err := b.Peek()
	if err != nil {
		return Record{}, err
	}
	b.peeked = nil
	return rec, nil
}

func (b *Body) read() (Record, error) {
	if b.trailer != nil {
		return Record{}, io.EOF
	}
	line, err := readLine(b.br, maxRecordLen)
	if err != nil || len(line) == 0 {
		return Record{}, fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	rec := Record{Kind: line[0]}
	body := line[1:]
	switch rec.Kind {
	case 'T':
		if err := json.Unmarshal(body, &rec.Section); err != nil || rec.Section.Name == "" {
			return Record{}, fmt.Errorf("%w: bad table record", ErrSnapshotCorrupt)
		}
		b.tables++
	case 'R':
		if b.tables == 0 {
			return Record{}, fmt.Errorf("%w: row outside a table", ErrSnapshotCorrupt)
		}
		rec.Row = bytes.Clone(body)
		b.rows++
	case 'E':
		var t trailer
		if err := json.Unmarshal(body, &t); err != nil || t.Tables != b.tables || t.Rows != b.rows {
			return Record{}, fmt.Errorf("%w: record count mismatch", ErrSnapshotCorrupt)
		}
		b.trailer = &t
	default:
		return Record{}, fmt.Errorf("%w: unknown record %q", ErrSnapshotCorrupt, rec.Kind)
	}
	return rec, nil
}

// readLine reads one line without its newline, failing beyond max bytes.
func readLine(br *bufio.Reader, max int) ([]byte, error) {
	var out []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(out)+len(chunk) > max+1 {
			return nil, fmt.Errorf("line longer than %d bytes", max)
		}
		out = append(out, chunk...)
		switch {
		case err == nil:
			return out[:len(out)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

// Kit is the content of a recovery kit file.
type Kit struct {
	Fingerprint string
	Recovery    crypto.Key
}

// ParseKit reads the recovery kit written by instance.RecoveryKitText.
func ParseKit(text string) (Kit, error) {
	var kit Kit
	var code string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if v, ok := cutLabel(line, instance.KitFingerprintLabels); ok {
			kit.Fingerprint = v
		} else if v, ok := cutLabel(line, instance.KitCodeLabels); ok {
			code = v
		}
	}
	if !strings.HasPrefix(kit.Fingerprint, "SHA256:") || code == "" {
		return Kit{}, ErrKitInvalid
	}
	k, err := instance.ParseRecoveryCode(code)
	if err != nil {
		return Kit{}, ErrKitInvalid
	}
	kit.Recovery = k
	return kit, nil
}

// cutLabel is what follows one of the labels at the start of a line.
func cutLabel(line string, labels []string) (string, bool) {
	for _, l := range labels {
		if v, ok := strings.CutPrefix(line, l); ok {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func normalizeFingerprint(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}
