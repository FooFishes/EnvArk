package backup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"uuid"

	"filippo.io/age"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5"

	"github.com/FooFishes/EnvArk/internal/apierr"
	"github.com/FooFishes/EnvArk/internal/db"
	"github.com/FooFishes/EnvArk/internal/httpapi"
	"github.com/FooFishes/EnvArk/internal/instance"
)

// Upload limits of a restore.
const (
	// MaxSnapshotSize is the largest snapshot file a restore accepts.
	MaxSnapshotSize = 4 << 30
	maxKitSize      = 64 << 10
	maxKeySize      = 64 << 10
	// uploadTimeout bounds receiving the upload.
	uploadTimeout = time.Hour
)

// Error codes of the restore.
const (
	CodeSnapshotMissing     = "snapshot_missing"
	CodeSnapshotInvalid     = "snapshot_invalid"
	CodeSnapshotTooNew      = "snapshot_too_new"
	CodeSnapshotCorrupt     = "snapshot_corrupt"
	CodeSnapshotMismatch    = "snapshot_incompatible"
	CodeBackupKeyRequired   = "backup_key_required"
	CodeBackupKeyInvalid    = "backup_key_invalid"
	CodeBackupKeyMismatch   = "backup_key_mismatch"
	CodeKitMissing          = "kit_missing"
	CodeKitInvalid          = "kit_invalid"
	CodeKitMismatch         = "kit_mismatch"
	CodeKitCodeInvalid      = "kit_code_invalid"
	CodeRestoreRunning      = "restore_running"
	CodeRestoreFailedServer = "restore_failed"
)

// restoreCode maps errors of reading and importing a snapshot to API codes.
func restoreCode(err error) string {
	switch {
	case errors.Is(err, ErrSnapshotInvalid):
		return CodeSnapshotInvalid
	case errors.Is(err, ErrSnapshotTooNew):
		return CodeSnapshotTooNew
	case errors.Is(err, ErrSnapshotCorrupt):
		return CodeSnapshotCorrupt
	case errors.Is(err, ErrIncompatibleSchema):
		return CodeSnapshotMismatch
	case errors.Is(err, ErrBackupKeyRequired):
		return CodeBackupKeyRequired
	case errors.Is(err, ErrBackupKeyInvalid):
		return CodeBackupKeyInvalid
	case errors.Is(err, ErrBackupKeyMismatch):
		return CodeBackupKeyMismatch
	case errors.Is(err, ErrKitInvalid):
		return CodeKitInvalid
	case errors.Is(err, ErrKitMismatch):
		return CodeKitMismatch
	case errors.Is(err, ErrAlreadyInitialized):
		return apierr.CodeAlreadyInitialized
	}
	return CodeRestoreFailedServer
}

// Restore states.
const (
	RestoreIdle      = "idle"
	RestoreRunning   = "running"
	RestoreSucceeded = "succeeded"
	RestoreFailed    = "failed"
)

// RestoreStatus reports the progress of a restore.
type RestoreStatus struct {
	State             string     `json:"state" enum:"idle,running,succeeded,failed"`
	RowsWritten       int64      `json:"rows_written"`
	RowsTotal         int64      `json:"rows_total"`
	SourceVersion     string     `json:"source_version,omitempty" doc:"Version of the EnvArk server that took the snapshot"`
	TargetVersion     string     `json:"target_version,omitempty" doc:"Version of this server"`
	Upgrade           bool       `json:"upgrade" doc:"Whether the snapshot comes from an older schema and is migrated"`
	Fingerprint       string     `json:"fingerprint,omitempty"`
	SnapshotCreatedAt *time.Time `json:"snapshot_created_at,omitempty"`
	ErrorCode         string     `json:"error_code,omitempty"`
}

type restoreJob struct {
	mu     sync.Mutex
	status RestoreStatus
}

func (j *restoreJob) get() RestoreStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.State == "" {
		return RestoreStatus{State: RestoreIdle}
	}
	return j.status
}

func (j *restoreJob) update(fn func(*RestoreStatus)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	fn(&j.status)
}

// claim marks a restore as running unless one already is.
func (j *restoreJob) claim() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.State == RestoreRunning {
		return false
	}
	j.status = RestoreStatus{State: RestoreRunning}
	return true
}

func registerRestore(api *httpapi.API, s *Service) {
	huma.Register(api.V1, huma.Operation{
		OperationID: "startRestore",
		Method:      http.MethodPost,
		Path:        "/setup/restore",
		Summary:     "Restore a new instance from a snapshot",
		Description: fmt.Sprintf("Upload a snapshot (at most %d GiB) and the recovery kit, or the root key recovery code printed on it, as multipart/form-data. "+
			"The files are checked before the call returns; the data is then written in the background, "+
			"see getRestore.", MaxSnapshotSize>>30),
		Tags:          []string{"instance"},
		DefaultStatus: http.StatusAccepted,
	}, s.startRestore)
	// The body is read as a stream, so Huma must not see it as an input body;
	// it is described in the contract after registration.
	if p := api.OpenAPI().Paths[httpapi.Prefix+"/setup/restore"]; p != nil && p.Post != nil {
		p.Post.RequestBody = &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{"multipart/form-data": {Schema: &huma.Schema{
				Type:     "object",
				Required: []string{"snapshot"},
				Properties: map[string]*huma.Schema{
					"snapshot":     {Type: "string", Format: "binary", Description: "Snapshot file"},
					"recovery_kit": {Type: "string", Format: "binary", Description: "Recovery kit file; or give recovery_code"},
					"recovery_code": {Type: "string", Description: "The root key recovery code printed on the recovery kit, in place of the file; " +
						"case and the separators between groups do not matter"},
					"backup_key": {Type: "string", Description: "age private key, when the snapshot is encrypted to a backup public key; used for this restore only"},
				},
			}}},
		}
	}
	huma.Register(api.V1, huma.Operation{
		OperationID: "getRestore",
		Method:      http.MethodGet,
		Path:        "/setup/restore",
		Summary:     "Progress of the restore started by startRestore",
		Tags:        []string{"instance"},
	}, s.restoreStatus)
}

// RestoreInput gives the handler the raw request so the snapshot is streamed.
type RestoreInput struct {
	hctx huma.Context
}

// Resolve implements huma.Resolver.
func (in *RestoreInput) Resolve(ctx huma.Context) []error {
	in.hctx = ctx
	return nil
}

// RestoreOutput reports the restore just started.
type RestoreOutput struct{ Body RestoreStatus }

func restoreError(status int, code string, err error) error {
	detail := code
	if err != nil {
		detail = err.Error()
	}
	return apierr.New(status, code, detail)
}

func (s *Service) startRestore(ctx context.Context, in *RestoreInput) (*RestoreOutput, error) {
	if err := s.requireUninitialized(ctx); err != nil {
		return nil, err
	}
	if !s.restore.claim() {
		return nil, apierr.Conflict(CodeRestoreRunning, "a restore is in progress")
	}
	started := false
	defer func() {
		if !started {
			s.restore.update(func(st *RestoreStatus) { *st = RestoreStatus{} })
		}
	}()

	up, err := s.receive(in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !started {
			up.discard()
		}
	}()

	r, err := Open(up.snapshot, up.identities)
	if err != nil {
		return nil, restoreError(http.StatusUnprocessableEntity, restoreCode(err), err)
	}
	h := r.Header()
	if h.SchemaVersion <= 0 {
		return nil, restoreError(http.StatusUnprocessableEntity, CodeSnapshotInvalid, nil)
	}
	srcRoot, err := r.Unlock(up.kit)
	if err != nil {
		return nil, restoreError(http.StatusUnprocessableEntity, restoreCode(err), err)
	}
	body, err := r.Body(srcRoot)
	if err != nil {
		return nil, restoreError(http.StatusUnprocessableEntity, restoreCode(err), err)
	}
	target, err := s.Keys.Root()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeSealed, "root key not loaded")
	}
	cur, err := schemaVersion(ctx, s.DB.Pool)
	if err != nil {
		return nil, apierr.Internal(err)
	}
	if h.SchemaVersion > cur {
		return nil, restoreError(http.StatusUnprocessableEntity, CodeSnapshotTooNew, nil)
	}

	created := h.CreatedAt
	s.restore.update(func(st *RestoreStatus) {
		*st = RestoreStatus{
			State: RestoreRunning, RowsTotal: h.TotalRows(), SourceVersion: h.ServerVersion, TargetVersion: s.Version,
			Upgrade: h.SchemaVersion < cur, Fingerprint: h.Fingerprint, SnapshotCreatedAt: &created,
		}
	})
	started = true
	jobCtx := context.WithoutCancel(ctx)
	go func() {
		defer up.discard()
		res, err := Import(jobCtx, s.DB.Pool, ImportOptions{
			Header: h, Body: body, SourceRoot: srcRoot, Kit: up.kit, TargetRoot: target, Migrations: Migrations,
			Progress: func(n int64) {
				s.restore.update(func(st *RestoreStatus) { st.RowsWritten = n })
			},
		})
		if err == nil {
			s.endSessions(jobCtx)
		}
		s.finishRestore(jobCtx, res, err)
	}()
	return &RestoreOutput{Body: s.restore.get()}, nil
}

// endSessions logs every restored user out. Browser sessions of the old
// instance live on in its Redis, which the new instance may share when only
// the database was lost; after a restore everyone logs in again.
func (s *Service) endSessions(ctx context.Context) {
	if s.Sessions == nil {
		return
	}
	rows, err := s.DB.Pool.Query(ctx, `select id from users`)
	var users []uuid.UUID
	if err == nil {
		users, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	for _, id := range users {
		if err != nil {
			break
		}
		err = s.Sessions.DeleteAllForUser(ctx, id, "")
	}
	if err != nil {
		s.Log.WarnContext(ctx, "end the sessions of restored users", "err", err)
	}
}

func (s *Service) finishRestore(ctx context.Context, res ImportResult, err error) {
	if err != nil {
		code := restoreCode(err)
		s.Log.ErrorContext(ctx, "restore failed", "code", code, "err", err)
		s.restore.update(func(st *RestoreStatus) { st.State, st.ErrorCode = RestoreFailed, code })
		return
	}
	s.Log.InfoContext(ctx, "instance restored from snapshot", "rows", res.Rows,
		"schema_from", res.FromSchema, "schema_to", res.ToSchema, "root_key_changed", res.Rewrapped)
	s.restore.update(func(st *RestoreStatus) { st.State, st.RowsWritten = RestoreSucceeded, res.Rows })
}

func (s *Service) restoreStatus(_ context.Context, _ *struct{}) (*RestoreOutput, error) {
	return &RestoreOutput{Body: s.restore.get()}, nil
}

func (s *Service) requireUninitialized(ctx context.Context) error {
	_, err := s.DB.GetInstance(ctx)
	if err == nil {
		return apierr.Conflict(apierr.CodeAlreadyInitialized, "instance already initialized")
	}
	if !db.IsNotFound(err) {
		return apierr.Internal(err)
	}
	return nil
}

// upload is the received restore request. The snapshot is spooled to a
// temporary file as it streams in, so memory stays bounded.
type upload struct {
	file       *os.File
	snapshot   io.Reader
	kit        Kit
	identities []age.Identity
}

func (u *upload) discard() {
	if u.file != nil {
		_ = u.file.Close()
		_ = os.Remove(u.file.Name())
	}
}

func (s *Service) receive(in *RestoreInput) (*upload, error) {
	mt, params, err := mime.ParseMediaType(in.hctx.Header("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return nil, apierr.New(http.StatusUnsupportedMediaType, apierr.CodeBadRequest, "expected multipart/form-data")
	}
	// A large snapshot takes longer than the server-wide timeouts allow.
	_ = in.hctx.SetReadDeadline(time.Now().Add(uploadTimeout))
	if _, w := humachi.Unwrap(in.hctx); w != nil {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
	}
	mr := multipart.NewReader(io.LimitReader(in.hctx.BodyReader(), MaxSnapshotSize+maxKitSize+maxKeySize+(1<<20)), params["boundary"])
	up := &upload{}
	var kitText, codeText, keyText string
	var haveKit bool
	fail := func(err error) (*upload, error) {
		up.discard()
		return nil, err
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fail(apierr.New(http.StatusBadRequest, apierr.CodeBadRequest, "malformed multipart body: "+err.Error()))
		}
		switch part.FormName() {
		case "snapshot":
			if up.file != nil {
				return fail(apierr.New(http.StatusBadRequest, apierr.CodeBadRequest, "more than one snapshot"))
			}
			if up.file, err = os.CreateTemp("", "envark-restore-*"); err != nil {
				return fail(apierr.Internal(err))
			}
			n, err := io.Copy(up.file, io.LimitReader(part, MaxSnapshotSize+1))
			if err != nil {
				return fail(apierr.New(http.StatusBadRequest, apierr.CodeBadRequest, "upload interrupted: "+err.Error()))
			}
			if n > MaxSnapshotSize {
				return fail(apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeFileTooLarge,
					fmt.Sprintf("snapshot larger than %d GiB", MaxSnapshotSize>>30)))
			}
		case "recovery_kit":
			b, err := readSmall(part, maxKitSize)
			if err != nil {
				return fail(restoreError(http.StatusUnprocessableEntity, CodeKitInvalid, err))
			}
			kitText, haveKit = string(b), true
		case "recovery_code":
			b, err := readSmall(part, maxKitSize)
			if err != nil {
				return fail(restoreError(http.StatusUnprocessableEntity, CodeKitCodeInvalid, err))
			}
			codeText = strings.TrimSpace(string(b))
		case "backup_key":
			b, err := readSmall(part, maxKeySize)
			if err != nil {
				return fail(restoreError(http.StatusUnprocessableEntity, CodeBackupKeyInvalid, err))
			}
			keyText = string(b)
		}
		_ = part.Close()
	}
	if up.file == nil {
		return fail(restoreError(http.StatusUnprocessableEntity, CodeSnapshotMissing, nil))
	}
	switch {
	case haveKit:
		if up.kit, err = ParseKit(kitText); err != nil {
			return fail(restoreError(http.StatusUnprocessableEntity, CodeKitInvalid, err))
		}
	case codeText != "":
		// The code alone names no instance: a code of another instance shows
		// as a kit that does not match the snapshot.
		k, err := instance.ParseRecoveryCode(codeText)
		if err != nil {
			return fail(restoreError(http.StatusUnprocessableEntity, CodeKitCodeInvalid, err))
		}
		up.kit = Kit{Recovery: k}
	default:
		return fail(restoreError(http.StatusUnprocessableEntity, CodeKitMissing, nil))
	}
	if keyText != "" {
		if up.identities, err = ParsePrivateKey(keyText); err != nil {
			return fail(restoreError(http.StatusUnprocessableEntity, CodeBackupKeyInvalid, err))
		}
	}
	if _, err := up.file.Seek(0, io.SeekStart); err != nil {
		return fail(apierr.Internal(err))
	}
	up.snapshot = bufio.NewReaderSize(up.file, 256<<10)
	return up, nil
}

func readSmall(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("larger than %d bytes", max)
	}
	return b, nil
}
