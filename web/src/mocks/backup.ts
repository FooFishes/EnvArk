/**
 * Mock API of 备份与恢复: storage targets, the backup public key, snapshots
 * and the restore of a fresh instance. Follows the server's rules
 * (internal/backup): instance administrators only, unique target names,
 * per-kind fields, one snapshot at a time, the retention count, and the same
 * error codes.
 *
 * A target whose fields contain "unreachable", "denied" or "missing" fails
 * the connection test and its snapshots with the matching reason. One whose
 * fields contain "nodelete" takes snapshots but cannot remove older ones.
 */
import { delay, HttpResponse, http } from 'msw';
import type {
  FieldError,
  Overview,
  Problem,
  PublicKeyInputBody,
  RestoreStatus,
  RetentionInputBody,
  Snapshot,
  Target,
  TargetBody,
  TestTargetInputBody,
  UpdateBackupTargetData,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { db } from './handlers';
import { account, can } from './membersDb';
import { staleAnswer, versionOf } from './version';

const API = '/api/v1/orgs/:org/instance/backup';
const SESSION_KEY = 'envark.mock.session';
const MODE_KEY = 'envark.mock.mode';
const ITEM = 'instance.backup';
const INTERVAL_HOURS = 24;
const DEFAULT_RETENTION = 30;
const MAX_RETENTION = 1000;
const PAGE = 50;
const HOUR = 3_600_000;

interface MTarget extends Omit<Target, 'version'> {
  secret: string;
}

/** Like the server: the version changes with every save of the target. */
const targetVersion = (t: MTarget) => versionOf(t.name, t.kind, t.location, t.updated_at);

/** The target as the console sees it. */
function targetOut({ secret: _, ...t }: MTarget): Target {
  return { ...t, version: targetVersion({ ...t, secret: '' }) };
}

interface BackupState {
  targets: MTarget[];
  publicKey: string | null;
  publicKeySetAt: string | null;
  /** Snapshots each target keeps. */
  retention: number;
  /** Newest first, like the server's list. */
  snapshots: Snapshot[];
  timers: ReturnType<typeof setTimeout>[];
  restore: RestoreStatus & { startedAt?: number };
}

/** Three days of nightly snapshots to two targets, all pushed. */
function seed(): BackupState {
  const created = new Date(Date.now() - 20 * 24 * HOUR).toISOString();
  const targets: MTarget[] = [
    {
      id: newId(),
      name: 'minio-backup',
      kind: 's3',
      location: 's3://envark-backup/prod',
      endpoint: 'http://minio:9000',
      bucket: 'envark-backup/prod',
      access_key_id: 'envark',
      has_secret: true,
      secret: 'minio-secret',
      created_at: created,
      updated_at: created,
    },
    {
      id: newId(),
      name: 'local',
      kind: 'local',
      location: '/var/backups/envark',
      path: '/var/backups/envark',
      has_secret: false,
      secret: '',
      created_at: created,
      updated_at: created,
    },
  ];
  const today = new Date();
  today.setHours(3, 0, 0, 0);
  if (today.getTime() > Date.now()) today.setDate(today.getDate() - 1);
  const snapshots: Snapshot[] = [];
  for (let day = 0; day < 3; day++) {
    const at = new Date(today.getTime() - day * 24 * HOUR);
    const run = newId();
    for (const t of targets) {
      snapshots.push({
        id: newId(),
        run_id: run,
        origin: 'schedule',
        target_name: t.name,
        target_kind: t.kind,
        started_at: at.toISOString(),
        finished_at: new Date(at.getTime() + 40_000).toISOString(),
        status: 'success',
        size: 49_073_356 - day * 314_573,
        object: objectName(at, true),
        encrypted: true,
      });
    }
  }
  return {
    targets,
    publicKey: 'age1qz8xj7v3n9k2m5w8r4t6y0p2s7d9f3g5h8j1k4l6z0x2c5v8b1n4m7k3vx',
    publicKeySetAt: new Date(Date.now() - 10 * 24 * HOUR).toISOString(),
    retention: DEFAULT_RETENTION,
    snapshots,
    timers: [],
    restore: { state: 'idle', rows_written: 0, rows_total: 0, upgrade: false },
  };
}

let state = seed();

export function resetBackup() {
  for (const t of state.timers) clearTimeout(t);
  state = seed();
}

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const field = (location: string, code: string): FieldError => ({ location, code });
const noContent = () => new HttpResponse(null, { status: 204 });

/** The caller when they hold the level on 备份与恢复, else an error answer. */
function allow(org: unknown, want: 'view' | 'edit'): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return can(u, ITEM, want) ? u : problem(403, 'forbidden');
}

function objectName(at: Date, encrypted: boolean) {
  const p = (n: number) => String(n).padStart(2, '0');
  const stamp = `${at.getUTCFullYear()}${p(at.getUTCMonth() + 1)}${p(at.getUTCDate())}-${p(at.getUTCHours())}${p(at.getUTCMinutes())}${p(at.getUTCSeconds())}`;
  return `envark-snapshot-${stamp}.snap${encrypted ? '.age' : ''}`;
}

function nextAt(): string | undefined {
  if (state.targets.length === 0) return undefined;
  const last = state.snapshots.find((s) => s.origin === 'schedule');
  const base = last?.started_at ?? state.targets.map((t) => t.created_at).sort()[0];
  return base ? new Date(new Date(base).getTime() + INTERVAL_HOURS * HOUR).toISOString() : undefined;
}

const running = () => state.snapshots.some((s) => s.status === 'running');

function overview(): Overview {
  return {
    targets: [...state.targets]
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map(targetOut),
    public_key: state.publicKey ?? undefined,
    public_key_set_at: state.publicKeySetAt ?? undefined,
    interval_hours: INTERVAL_HOURS,
    next_at: nextAt(),
    running: running(),
    retention: state.retention,
    retention_version: versionOf(state.retention),
    public_key_version: versionOf(state.publicKey ?? ''),
  };
}

/** The time stamp in the name of a snapshot file; undefined for other files. */
const stampOf = (name = '') => /^envark-snapshot-(\d{8}-\d{6})\.snap(\.age)?$/.exec(name)?.[1];

/**
 * After a push to a target succeeded, marks the target's snapshots beyond
 * the retention count as removed, newest kept by the time in the file name;
 * the one just pushed always stays. Returns how many were removed.
 */
function prune(pushed: Snapshot): number {
  const held = state.snapshots
    .filter(
      (s) =>
        s.target_name === pushed.target_name &&
        s.status === 'success' &&
        !s.pruned_at &&
        s.id !== pushed.id &&
        stampOf(s.object) !== undefined,
    )
    .sort((a, b) => (stampOf(b.object) ?? '').localeCompare(stampOf(a.object) ?? ''));
  const removed = held.slice(state.retention - 1);
  const now = new Date().toISOString();
  for (const s of removed) s.pruned_at = now;
  return removed.length;
}

/** The reason a target fails, from the keywords in its fields. */
type Fields = Pick<TargetBody, 'endpoint' | 'bucket' | 'path' | 'access_key_id' | 'username'>;

const fieldText = (t: Fields) => [t.endpoint, t.bucket, t.path, t.access_key_id, t.username].join(' ');

function failure(t: Fields) {
  const text = fieldText(t);
  if (text.includes('unreachable')) return 'target_unreachable';
  if (text.includes('denied')) return 'target_denied';
  if (text.includes('missing')) return 'target_not_found';
  return undefined;
}

/** The reason removing older snapshots from a target fails. */
const pruneFailure = (t: Fields) => (fieldText(t).includes('nodelete') ? 'target_denied' : undefined);

const namePattern = /^[A-Za-z0-9._-]{1,64}$/;
const bucketPattern = /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/;

function validEndpoint(raw: string | undefined, allowPath: boolean) {
  try {
    const u = new URL((raw ?? '').trim());
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
    return allowPath || u.pathname.replace(/\/+$/, '') === '';
  } catch {
    return false;
  }
}

/** Checks a target like the server; existing is the saved one whose secret is kept. */
function validate(
  b: TargetBody,
  existing?: MTarget,
): { fields: FieldError[]; target: Omit<MTarget, 'id' | 'created_at' | 'updated_at'> } {
  const fields: FieldError[] = [];
  const name = (b.name ?? '').trim();
  if (!namePattern.test(name)) fields.push(field('body.name', 'invalid_target_name'));
  const canKeep = existing !== undefined && existing.kind === b.kind && existing.has_secret;
  const t: Omit<MTarget, 'id' | 'created_at' | 'updated_at'> = {
    name,
    kind: b.kind,
    location: '',
    has_secret: false,
    secret: '',
  };
  const secret = b.secret ?? '';
  if (b.kind === 's3' || b.kind === 'r2') {
    if (!validEndpoint(b.endpoint, false)) fields.push(field('body.endpoint', 'invalid_endpoint'));
    const [bucket = '', ...rest] = (b.bucket ?? '')
      .trim()
      .replace(/^\/+|\/+$/g, '')
      .split('/');
    if (!bucketPattern.test(bucket)) fields.push(field('body.bucket', 'invalid_bucket'));
    const prefix = rest.join('/').replace(/^\/+|\/+$/g, '');
    t.endpoint = (b.endpoint ?? '').trim().replace(/\/+$/, '');
    t.bucket = prefix ? `${bucket}/${prefix}` : bucket;
    t.location = `${b.kind}://${t.bucket}`;
    t.access_key_id = (b.access_key_id ?? '').trim();
    if (!t.access_key_id) fields.push(field('body.access_key_id', 'required'));
    if (!secret && !canKeep) fields.push(field('body.secret', 'required'));
  } else if (b.kind === 'webdav') {
    if (!validEndpoint(b.endpoint, true)) fields.push(field('body.endpoint', 'invalid_endpoint'));
    t.endpoint = (b.endpoint ?? '').trim();
    t.location = t.endpoint;
    t.username = (b.username ?? '').trim() || undefined;
  } else {
    const p = (b.path ?? '').trim();
    if (!p.startsWith('/')) fields.push(field('body.path', 'invalid_path'));
    t.path = p;
    t.location = p;
  }
  if (b.kind !== 'local') {
    t.secret = secret || (canKeep ? existing.secret : '');
    t.has_secret = t.secret !== '';
  }
  return { fields, target: t };
}

function nameTaken(name: string, except?: string) {
  return state.targets.some((t) => t.id !== except && t.name.toLowerCase() === name.toLowerCase());
}

function record(actor: string, action: string, resourceType: string, resource: string, detail = {}) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: 'user',
    actor,
    action,
    resourceType,
    resource,
    result: 'success',
    ip: '127.0.0.1',
    detail,
  });
}

const publicKeyPattern = /^age1(pq1)?[02-9ac-hj-np-z]{58,}$/;

/** The kit text written by the server: fingerprint and recovery code lines. */
function parseKit(text: string): { fingerprint: string } | null {
  const fp = /(?:Instance fingerprint|实例指纹)\s+(SHA256:[0-9a-f ]+)/.exec(text)?.[1];
  const code = /根密钥恢复码\s+(\S+)/.exec(text)?.[1];
  return fp && code ? { fingerprint: fp.trim() } : null;
}

const normalize = (fp: string) => fp.replace(/\s+/g, '').toLowerCase();

/** The restore advances with time: written rows grow until the total is reached. */
const RESTORE_MS = 2400;

function restoreStatus(): RestoreStatus {
  const r = state.restore;
  if (r.state === 'running' && r.startedAt !== undefined) {
    const done = Math.min(1, (Date.now() - r.startedAt) / RESTORE_MS);
    r.rows_written = Math.round(r.rows_total * done);
    if (done >= 1) {
      r.state = 'succeeded';
      db.initialized = true;
      globalThis.localStorage?.setItem(MODE_KEY, 'ready');
      db.audit.unshift({
        id: newId(),
        at: new Date().toISOString(),
        actorType: 'system',
        actor: 'system',
        action: 'instance.restore',
        resourceType: 'instance',
        resource: r.fingerprint ?? '',
        result: 'success',
        ip: '127.0.0.1',
        detail: { source_version: r.source_version },
      });
    }
  }
  const { startedAt: _, ...out } = r;
  return out;
}

export const backupHandlers = [
  http.get(API, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    return HttpResponse.json<Overview>(overview());
  }),

  http.get(`${API}/status`, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const finished = state.snapshots.find((s) => s.status !== 'running');
    const latest = finished ? state.snapshots.filter((s) => s.run_id === finished.run_id) : [];
    const failures = latest
      .filter((s) => s.status === 'failure')
      .map((s) => ({ target_name: s.target_name, started_at: s.started_at, error_code: s.error_code ?? '' }))
      .sort((a, b) => a.target_name.localeCompare(b.target_name));
    return HttpResponse.json({ failed: failures.length > 0, failures });
  }),

  http.post(`${API}/targets/test`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as TestTargetInputBody;
    const existing = body.id ? state.targets.find((t) => t.id === body.id) : undefined;
    if (body.id && !existing) return problem(404, 'not_found');
    const { fields } = validate(body, existing);
    if (fields.length > 0) return problem(422, 'validation_failed', fields);
    await delay(400);
    const reason = failure(body);
    return reason ? problem(422, reason) : noContent();
  }),

  http.post(`${API}/targets`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as TargetBody;
    const { fields, target } = validate(body);
    if (fields.length > 0) return problem(422, 'validation_failed', fields);
    if (nameTaken(target.name)) return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    const now = new Date().toISOString();
    const t: MTarget = { ...target, id: newId(), created_at: now, updated_at: now };
    state.targets.push(t);
    record(u.username, 'backup.target_create', 'backup_target', t.name, {
      kind: t.kind,
      location: t.location,
    });
    return HttpResponse.json<Target>(targetOut(t), { status: 201 });
  }),

  http.put(`${API}/targets/:target`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const cur = state.targets.find((t) => t.id === params.target);
    if (!cur) return problem(404, 'not_found');
    const body = (await request.json()) as UpdateBackupTargetData['body'];
    const refused = staleAnswer(body.version, targetVersion(cur));
    if (refused) return refused;
    const { fields, target } = validate(body, cur);
    if (fields.length > 0) return problem(422, 'validation_failed', fields);
    if (nameTaken(target.name, cur.id)) return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    const next: MTarget = {
      ...target,
      id: cur.id,
      created_at: cur.created_at,
      updated_at: new Date().toISOString(),
    };
    state.targets = state.targets.map((t) => (t.id === cur.id ? next : t));
    record(u.username, 'backup.target_update', 'backup_target', next.name, {
      kind: next.kind,
      location: next.location,
    });
    return HttpResponse.json<Target>(targetOut(next));
  }),

  http.delete(`${API}/targets/:target`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const cur = state.targets.find((t) => t.id === params.target);
    if (!cur) return problem(404, 'not_found');
    state.targets = state.targets.filter((t) => t.id !== cur.id);
    record(u.username, 'backup.target_delete', 'backup_target', cur.name);
    return noContent();
  }),

  http.put(`${API}/public-key`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const sent = (await request.json()) as PublicKeyInputBody;
    const refused = staleAnswer(sent.version, versionOf(state.publicKey ?? ''));
    if (refused) return refused;
    const key = sent.public_key.trim();
    if (!publicKeyPattern.test(key))
      return problem(422, 'validation_failed', [field('body.public_key', 'invalid_public_key')]);
    state.publicKey = key;
    state.publicKeySetAt = new Date().toISOString();
    record(u.username, 'backup.key_set', 'backup_key', key);
    return HttpResponse.json({
      public_key: key,
      public_key_set_at: state.publicKeySetAt,
      version: versionOf(key),
    });
  }),

  http.delete(`${API}/public-key`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    if (state.publicKey) record(u.username, 'backup.key_clear', 'backup_key', state.publicKey);
    state.publicKey = null;
    state.publicKeySetAt = null;
    return noContent();
  }),

  http.put(`${API}/retention`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const sent = (await request.json()) as Partial<RetentionInputBody>;
    const refused = staleAnswer(sent.version, versionOf(state.retention));
    if (refused) return refused;
    const n = sent.retention;
    if (typeof n !== 'number' || !Number.isInteger(n))
      return problem(422, 'validation_failed', [field('body.retention', 'invalid')]);
    if (n < 1 || n > MAX_RETENTION)
      return problem(422, 'validation_failed', [field('body.retention', 'invalid_retention')]);
    if (n !== state.retention) {
      record(u.username, 'backup.retention_update', 'backup_retention', String(n), {
        previous_retention: state.retention,
        retention: n,
      });
      state.retention = n;
    }
    return HttpResponse.json({ retention: n, version: versionOf(n) });
  }),

  http.get(`${API}/snapshots`, ({ params, request }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const cursor = new URL(request.url).searchParams.get('cursor');
    const start = cursor ? Number(cursor) : 0;
    if (!Number.isInteger(start) || start < 0)
      return problem(422, 'validation_failed', [field('query.cursor', 'invalid')]);
    const page = state.snapshots.slice(start, start + PAGE);
    const more = start + PAGE < state.snapshots.length;
    return HttpResponse.json({ snapshots: page, next_cursor: more ? String(start + PAGE) : undefined });
  }),

  http.post(`${API}/snapshots`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    if (running()) return problem(409, 'backup_running');
    if (state.targets.length === 0) return problem(409, 'no_backup_target');
    const run = newId();
    const at = new Date();
    const encrypted = state.publicKey !== null;
    const rows: Snapshot[] = state.targets.map((t) => ({
      id: newId(),
      run_id: run,
      origin: 'manual',
      target_name: t.name,
      target_kind: t.kind,
      started_at: at.toISOString(),
      status: 'running',
      encrypted,
    }));
    state.snapshots.unshift(...rows);
    const targets = [...state.targets];
    state.timers.push(
      setTimeout(() => {
        const failed: string[] = [];
        const pruneFailed: string[] = [];
        const pruned: Record<string, number> = {};
        for (const [i, row] of rows.entries()) {
          const t = targets[i];
          const reason = t ? failure(t) : 'target_write_failed';
          row.finished_at = new Date().toISOString();
          row.object = objectName(at, encrypted);
          if (reason) {
            row.status = 'failure';
            row.error_code = reason;
            failed.push(row.target_name);
          } else {
            row.status = 'success';
            row.size = 49_402_102;
            const pruneReason = t && pruneFailure(t);
            if (pruneReason) {
              row.prune_error_code = pruneReason;
              pruneFailed.push(row.target_name);
            } else {
              const n = prune(row);
              if (n > 0) pruned[row.target_name] = n;
            }
          }
        }
        record(u.username, 'backup.snapshot', 'backup', objectName(at, encrypted), {
          origin: 'manual',
          failed,
          ...(Object.keys(pruned).length > 0 && { pruned }),
          ...(pruneFailed.length > 0 && { prune_failed: pruneFailed }),
        });
      }, 1200),
    );
    return HttpResponse.json({ run_id: run }, { status: 202 });
  }),

  // Restore on a fresh instance ---------------------------------------------
  http.post('/api/v1/setup/restore', async ({ request }) => {
    if (db.initialized) return problem(409, 'already_initialized');
    if (state.restore.state === 'running') return problem(409, 'restore_running');
    const form = await request.formData();
    const snapshot = form.get('snapshot');
    const kitFile = form.get('recovery_kit');
    const code = form.get('recovery_code');
    const backupKey = form.get('backup_key');
    if (!(snapshot instanceof Blob)) return problem(422, 'snapshot_missing');
    let kit: { fingerprint: string } | undefined;
    if (kitFile instanceof Blob) {
      const parsed = parseKit(await kitFile.text());
      if (!parsed) return problem(422, 'kit_invalid');
      kit = parsed;
    } else if (typeof code === 'string' && code.trim()) {
      // A typed code names no instance; any well-formed one matches here.
      if (!/^[A-Z2-7]{52}$/.test(code.replace(/[\s-]/g, '').toUpperCase()))
        return problem(422, 'kit_code_invalid');
    } else {
      return problem(422, 'kit_missing');
    }
    if (typeof backupKey === 'string' && backupKey.trim() && !/^AGE-SECRET-KEY-/m.test(backupKey))
      return problem(422, 'backup_key_invalid');

    const head = await snapshot.slice(0, 64 * 1024).text();
    let source = {
      version: 'v1.0.0',
      fingerprint: kit?.fingerprint ?? 'SHA256:9c41 7ad2 03fe 6b18',
      rows: 1200,
      schema: 3,
    };
    if (head.startsWith('age-encryption.org/v1\n')) {
      if (typeof backupKey !== 'string' || !backupKey.trim()) return problem(422, 'backup_key_required');
      if (backupKey.includes('WRONG')) return problem(422, 'backup_key_mismatch');
    } else {
      const [magic, header] = head.split('\n');
      if (magic !== 'envark-snapshot 1') {
        return problem(422, magic?.startsWith('envark-snapshot ') ? 'snapshot_too_new' : 'snapshot_invalid');
      }
      try {
        const h = JSON.parse(header ?? '') as {
          server_version: string;
          fingerprint: string;
          schema_version: number;
          tables?: { rows: number }[];
        };
        source = {
          version: h.server_version,
          fingerprint: h.fingerprint,
          schema: h.schema_version,
          rows: (h.tables ?? []).reduce((n, t) => n + t.rows, 0) || 1200,
        };
      } catch {
        return problem(422, 'snapshot_invalid');
      }
      if (kit && normalize(source.fingerprint) !== normalize(kit.fingerprint))
        return problem(422, 'kit_mismatch');
    }
    state.restore = {
      state: 'running',
      rows_written: 0,
      rows_total: source.rows,
      source_version: source.version,
      target_version: 'dev (mock)',
      upgrade: source.schema < 3,
      fingerprint: source.fingerprint,
      snapshot_created_at: new Date(Date.now() - 6 * HOUR).toISOString(),
      startedAt: Date.now(),
    };
    return HttpResponse.json<RestoreStatus>(restoreStatus(), { status: 202 });
  }),

  http.get('/api/v1/setup/restore', () => HttpResponse.json<RestoreStatus>(restoreStatus())),
];

/** For tests: makes the latest run of the scheduled snapshots fail at one target. */
export function failLatestSnapshot(target = 'minio-backup', code = 'target_unreachable') {
  const latest = state.snapshots.find((s) => s.status !== 'running');
  const row = latest && state.snapshots.find((s) => s.run_id === latest.run_id && s.target_name === target);
  if (!row) return;
  row.status = 'failure';
  row.error_code = code;
  row.size = undefined;
}

/** For tests: removes every storage target and snapshot. */
export function emptyBackup() {
  state.targets = [];
  state.snapshots = [];
  state.publicKey = null;
  state.publicKeySetAt = null;
}

/** For tests: lets the next snapshots of a target take but fail to remove older ones. */
export function failPruning(target = 'local') {
  const t = state.targets.find((x) => x.name === target);
  if (t) t.path = `${t.path ?? ''}/nodelete`;
}
