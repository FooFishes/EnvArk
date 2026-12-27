/**
 * Mock API of database connections, automatic rotation and dynamic
 * credentials (同步与轮换 › 数据库、自动轮换、动态凭据). Follows the server's
 * rules (internal/providers/databases): connections belong to projects, the
 * 数据库 settings item or a project grant manages them, requesting
 * credentials takes a grant, rotated keys cannot be edited by hand, and the
 * same error codes.
 *
 * The mock has no finer grants than the project access of members: write
 * manages and requests, read only requests. A connection whose host contains
 * "unreachable", "denied" or "missing" fails the connection test, rotations
 * and requests with the matching reason; rotating the account "missing"
 * fails with platform_not_found.
 */
import { delay, HttpResponse, http } from 'msw';
import type {
  Credential,
  Database,
  FieldError,
  NewCredential,
  Problem,
  Rotation,
  UpdateDatabaseData,
  UpdateDatabaseInputBody,
} from '@/api/gen/types.gen';
import { type MChangeset, type MUser, newId, updateKey } from './db';
import { gatewayExists, gatewayOnline } from './gateways';
import { db } from './handlers';
import { account, can } from './membersDb';
import { staleAnswer, versionOf } from './version';

/** The settings of a connection as the form sends them. */
type DatabaseSettings = UpdateDatabaseInputBody;

const ORG = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const ITEM = 'sync.databases';
const DAY = 86_400_000;
const HOUR = 3_600_000;

interface MDatabase extends Omit<Database, 'can' | 'rotations' | 'live_credentials' | 'dynamic' | 'version'> {
  id: string;
  password: string;
}

interface MRotation extends Omit<Rotation, 'can' | 'version'> {
  secretId: string;
}

interface MCredential extends Omit<Credential, 'can'> {
  requesterId: string;
}

interface State {
  databases: MDatabase[];
  rotations: MRotation[];
  credentials: MCredential[];
}

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const ahead = (ms: number) => new Date(Date.now() + ms).toISOString();

function seed(): State {
  const base = {
    created_by: 'alice',
    tls: 'disable' as const,
    grant_acl: '',
    grant_roles: [] as string[],
    gateway: '',
  };
  const databases: MDatabase[] = [
    {
      ...base,
      id: newId(),
      project: 'payment-api',
      name: 'payment-db',
      kind: 'postgres',
      host: 'db-prod.internal',
      port: 5432,
      database: 'payment',
      username: 'envark_admin',
      tls: 'require',
      grant_roles: ['payment_readonly'],
      password: 'pw',
      created_at: ago(20 * DAY),
    },
    {
      ...base,
      id: newId(),
      project: 'payment-api',
      name: 'payment-cache',
      kind: 'redis',
      host: 'cache-prod.internal',
      port: 6379,
      database: '',
      username: 'envark',
      grant_acl: '~cache:* +@read',
      password: 'pw',
      created_at: ago(12 * DAY),
    },
    {
      ...base,
      id: newId(),
      project: 'data-pipeline',
      name: 'warehouse',
      kind: 'postgres',
      host: 'ch-prod.internal',
      gateway: 'office',
      port: 5432,
      database: 'dw',
      username: 'postgres',
      password: 'pw',
      created_at: ago(40 * DAY),
    },
  ];
  const state: State = { databases, rotations: [], credentials: [] };
  const warehouse = keyAt('data-pipeline', 'prod', '/warehouse', 'WAREHOUSE_PASSWORD');
  if (warehouse)
    state.rotations.push({
      id: newId(),
      project: 'data-pipeline',
      database: 'warehouse',
      database_kind: 'postgres',
      environment: 'prod',
      folder: '/warehouse',
      key: 'WAREHOUSE_PASSWORD',
      secretId: warehouse.id,
      username: 'etl',
      period_days: 30,
      next_at: ahead(18 * DAY),
      last_rotated_at: ago(12 * DAY),
      status: 'success',
      created_by: 'dave',
      created_at: ago(40 * DAY),
    });
  const alice = db.users.find((u) => u.username === 'alice');
  if (alice)
    state.credentials.push({
      id: newId(),
      project: 'payment-api',
      database: 'payment-db',
      database_kind: 'postgres',
      username: 'envark_k3m9q2x7p4za',
      requester: 'alice',
      requester_type: 'user',
      requesterId: alice.id,
      created_at: ago(20 * 60_000),
      expires_at: ahead(40 * 60_000),
      status: 'active',
    });
  return state;
}

let state: State = { databases: [], rotations: [], credentials: [] };
let seeded = false;

function current(): State {
  if (!seeded) {
    state = seed();
    seeded = true;
  }
  return state;
}

export function resetDatabases() {
  seeded = false;
}

function keyAt(project: string, env: string, folder: string, key: string) {
  const p = db.projects.find((x) => x.name === project);
  const e = p && db.envs.find((x) => x.projectId === p.id && x.name === env);
  return e
    ? db.keys.find((k) => k.envId === e.id && k.folder === folder && k.key === key && !k.deleted)
    : undefined;
}

/** Ids of the keys under automatic rotation. */
export function rotatedKeyIds(): Set<string> {
  return new Set(current().rotations.map((r) => r.secretId));
}

/** How many connections reach their database through a gateway. */
export function databasesThrough(gateway: string): number {
  return current().databases.filter((d) => d.gateway === gateway).length;
}

/** Names of the database connections of a project. */
export function projectDatabases(project: string): string[] {
  return current()
    .databases.filter((d) => d.project === project)
    .map((d) => d.name)
    .sort();
}

/** Keys under automatic rotation in an environment, as folder/KEY. */
export function rotatedKeysIn(envId: string): string[] {
  const ids = rotatedKeyIds();
  return db.keys
    .filter((k) => k.envId === envId && !k.deleted && ids.has(k.id))
    .map((k) => `${k.folder === '/' ? '' : k.folder}/${k.key}`);
}

function problem(status: number, code: string, fields: FieldError[] = [], detail?: string) {
  const body: Problem = { status, code, title: code, detail, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const field = (location: string, code: string): FieldError => ({ location, code });
const noContent = () => new HttpResponse(null, { status: 204 });

function caller(org: unknown): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return u;
}

/** What the user may do with the connections of a project. */
function canIn(u: MUser, project: string) {
  const view = u.role === 'org_admin' || u.role === 'auditor' || can(u, ITEM, 'view');
  const edit = u.role === 'org_admin' || can(u, ITEM, 'edit');
  const access = u.role === 'member' ? db.memberAccess[project] : undefined;
  return {
    see: view || access !== undefined,
    manage: edit || access === 'write',
    request: u.role === 'org_admin' || access !== undefined,
    viewAll: view,
  };
}

/** The database flags of a project for the project list. */
export function databaseFlags(u: MUser, project: string) {
  const c = canIn(u, project);
  return { databases: c.see || c.manage, add_database: c.manage };
}

const hasGrant = (d: MDatabase) =>
  d.kind === 'redis' ? d.grant_acl.trim() !== '' : d.grant_roles.length > 0;

/** Like the server: what the form changes and shows, the password left out. */
const databaseVersion = (d: MDatabase) =>
  versionOf(d.host, d.port, d.database, d.username, d.tls, d.grant_roles, d.grant_acl, d.gateway);

function view(u: MUser, d: MDatabase): Database {
  const { id: _, password: __, ...rest } = d;
  const c = canIn(u, d.project);
  const s = current();
  return {
    ...rest,
    username: c.manage || c.viewAll ? d.username : '',
    dynamic: hasGrant(d),
    rotations: s.rotations.filter((r) => r.project === d.project && r.database === d.name).length,
    live_credentials: s.credentials.filter((x) => x.project === d.project && x.database === d.name).length,
    can: { manage: c.manage, request: c.request },
    version: databaseVersion(d),
  };
}

function rotationView(u: MUser, r: MRotation): Rotation {
  const { secretId: _, ...rest } = r;
  return { ...rest, can: { manage: canIn(u, r.project).manage }, version: versionOf(r.period_days) };
}

function credentialView(u: MUser, c: MCredential): Credential {
  const { requesterId, ...rest } = c;
  const mine = requesterId === u.id;
  return { ...rest, can: { revoke: c.status === 'active' && (mine || canIn(u, c.project).manage) } };
}

const seesCredential = (u: MUser, c: MCredential) =>
  c.requesterId === u.id || canIn(u, c.project).manage || canIn(u, c.project).viewAll;

/** Projects of ?project=a&project=b, or ?project=a,b. */
function projectsOf(request: Request): string[] {
  return new URL(request.url).searchParams
    .getAll('project')
    .flatMap((p) => p.split(','))
    .filter(Boolean);
}

/** The reason a connection fails: its gateway is offline, or keywords in its host. */
function failure(host: string, gateway = ''): string | null {
  if (gateway && !gatewayOnline(gateway)) return 'platform_unreachable';
  if (host.includes('unreachable')) return 'platform_unreachable';
  if (host.includes('denied')) return 'platform_denied';
  if (host.includes('missing')) return 'platform_not_found';
  return null;
}

const answers: Record<string, string> = {
  platform_unreachable: 'dial tcp 10.0.0.5:5432: connect: connection refused',
  platform_denied: 'password authentication failed for user "envark_admin"',
  platform_not_found: 'role "missing" does not exist',
};

function answerFor(reason: string, gateway = ''): string {
  if (gateway && !gatewayOnline(gateway)) return `gateway ${gateway} is offline`;
  return answers[reason] ?? '';
}

const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

function settingsProblems(kind: string, s: DatabaseSettings): FieldError[] {
  const out: FieldError[] = [];
  if (s.gateway && !gatewayExists(s.gateway)) out.push(field('body.gateway', 'gateway_not_found'));
  if (!s.host?.trim()) out.push(field('body.host', 'required'));
  else if (/[\s/]/.test(s.host.trim())) out.push(field('body.host', 'invalid_setting'));
  if (kind === 'postgres') {
    if (!s.database?.trim()) out.push(field('body.database', 'required'));
    if (!s.username?.trim()) out.push(field('body.username', 'required'));
    if (s.grant_acl?.trim()) out.push(field('body.grant_acl', 'invalid_setting'));
  } else {
    if (s.grant_roles?.length) out.push(field('body.grant_roles', 'invalid_setting'));
    if (/(^|\s)(on|off|reset|nopass|resetpass|[<>#!]\S*)(\s|$)/i.test(s.grant_acl ?? ''))
      out.push(field('body.grant_acl', 'invalid_setting'));
  }
  return out;
}

function apply(d: MDatabase, kind: string, s: DatabaseSettings) {
  d.host = s.host.trim();
  d.port = s.port || (kind === 'redis' ? 6379 : 5432);
  d.database = kind === 'postgres' ? (s.database ?? '').trim() : '';
  d.username = (s.username ?? '').trim();
  d.tls = s.tls ?? 'disable';
  const roles = (s.grant_roles ?? []).map((r: string) => r.trim()).filter(Boolean);
  d.grant_roles = kind === 'postgres' ? [...new Set(roles)] : [];
  d.grant_acl = kind === 'redis' ? (s.grant_acl ?? '').trim().split(/\s+/).filter(Boolean).join(' ') : '';
  d.gateway = (s.gateway ?? '').trim();
  if (s.password) d.password = s.password;
}

function findDB(project: unknown, name: unknown) {
  return current().databases.find((d) => d.project === project && d.name === name);
}

/** The connection when the caller sees it, else an error answer. */
function load(u: MUser, project: unknown, name: unknown): MDatabase | Response {
  if (!db.projects.some((p) => p.name === project) || !canIn(u, String(project)).see)
    return problem(404, 'project_not_found');
  const d = findDB(project, name);
  return d ? d : problem(404, 'database_not_found');
}

const randomOf = (chars: string, n: number) =>
  Array.from(crypto.getRandomValues(new Uint8Array(n)), (b) => chars[b % chars.length]).join('');
const newPassword = () => randomOf('ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789', 32);

/** Writes a new password to the key as 自动轮换. */
function writeRotated(secretId: string) {
  const k = db.keys.find((x) => x.id === secretId);
  if (!k) return;
  const at = new Date().toISOString();
  const cs: MChangeset = {
    id: newId(),
    envId: k.envId,
    kind: 'rotation',
    at,
    by: 'Automatic rotation',
    rollbackTo: null,
    items: [],
  };
  db.changesets.push(cs);
  updateKey(db, k, { value: newPassword() }, 'Automatic rotation', at, 'update', cs);
}

export const databaseHandlers = [
  http.get(`${ORG}/databases`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const projects = projectsOf(request);
    const out = current()
      .databases.filter(
        (d) => (projects.length === 0 || projects.includes(d.project)) && canIn(u, d.project).see,
      )
      .sort((a, b) => a.project.localeCompare(b.project) || a.name.localeCompare(b.name))
      .map((d) => view(u, d));
    return HttpResponse.json({ databases: out });
  }),

  http.get(`${ORG}/databases/rotations`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const projects = projectsOf(request);
    const out = current()
      .rotations.filter(
        (r) => (projects.length === 0 || projects.includes(r.project)) && canIn(u, r.project).see,
      )
      .map((r) => rotationView(u, r));
    return HttpResponse.json({ rotations: out });
  }),

  http.get(`${ORG}/databases/credentials`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const projects = projectsOf(request);
    const out = current()
      .credentials.filter(
        (c) => (projects.length === 0 || projects.includes(c.project)) && seesCredential(u, c),
      )
      .sort((a, b) => a.expires_at.localeCompare(b.expires_at))
      .map((c) => credentialView(u, c));
    return HttpResponse.json({ credentials: out });
  }),

  http.post(`${ORG}/projects/:project/databases/test`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const project = String(params.project);
    if (!canIn(u, project).see) return problem(404, 'project_not_found');
    const b = (await request.json()) as DatabaseSettings & { kind: string; name?: string };
    if (b.name) {
      const d = load(u, project, b.name);
      if (d instanceof Response) return d;
      if (!canIn(u, project).manage) return problem(403, 'forbidden');
    } else if (!canIn(u, project).manage) return problem(403, 'forbidden');
    const bad = settingsProblems(b.kind, b);
    if (bad.length) return problem(422, 'validation_failed', bad);
    await delay(400);
    const reason = failure(b.host, b.gateway);
    if (reason) return problem(422, reason, [], answerFor(reason, b.gateway));
    return noContent();
  }),

  http.post(`${ORG}/projects/:project/databases`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const project = String(params.project);
    if (!db.projects.some((p) => p.name === project) || !canIn(u, project).see)
      return problem(404, 'project_not_found');
    if (!canIn(u, project).manage) return problem(403, 'forbidden');
    const b = (await request.json()) as DatabaseSettings & { kind: 'postgres' | 'redis'; name: string };
    const name = b.name.trim();
    const fields = settingsProblems(b.kind, b);
    if (!namePattern.test(name)) fields.unshift(field('body.name', 'invalid_database_name'));
    if (fields.length) return problem(422, 'validation_failed', fields);
    if (findDB(project, name)) return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    const d: MDatabase = {
      id: newId(),
      project,
      name,
      kind: b.kind,
      host: '',
      port: 0,
      database: '',
      username: '',
      tls: 'disable',
      grant_roles: [],
      grant_acl: '',
      gateway: '',
      password: '',
      created_by: u.username,
      created_at: new Date().toISOString(),
    };
    apply(d, b.kind, b);
    current().databases.push(d);
    return HttpResponse.json(view(u, d), { status: 201 });
  }),

  http.get(`${ORG}/projects/:project/databases/:name`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const d = load(u, params.project, params.name);
    return d instanceof Response ? d : HttpResponse.json(view(u, d));
  }),

  http.patch(`${ORG}/projects/:project/databases/:name`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const d = load(u, params.project, params.name);
    if (d instanceof Response) return d;
    if (!canIn(u, d.project).manage) return problem(403, 'forbidden');
    const b = (await request.json()) as UpdateDatabaseData['body'];
    const refused = staleAnswer(b.version, databaseVersion(d));
    if (refused) return refused;
    const bad = settingsProblems(d.kind, b);
    if (bad.length) return problem(422, 'validation_failed', bad);
    apply(d, d.kind, b);
    return HttpResponse.json(view(u, d));
  }),

  http.delete(`${ORG}/projects/:project/databases/:name`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const d = load(u, params.project, params.name);
    if (d instanceof Response) return d;
    if (!canIn(u, d.project).manage) return problem(403, 'forbidden');
    const s = current();
    const used =
      s.rotations.some((r) => r.project === d.project && r.database === d.name) ||
      s.credentials.some((c) => c.project === d.project && c.database === d.name);
    if (used) return problem(409, 'database_in_use');
    s.databases = s.databases.filter((x) => x !== d);
    return noContent();
  }),

  http.post(`${ORG}/projects/:project/databases/:name/rotations`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const d = load(u, params.project, params.name);
    if (d instanceof Response) return d;
    if (!canIn(u, d.project).manage) return problem(403, 'forbidden');
    const b = (await request.json()) as {
      username: string;
      environment: string;
      folder?: string;
      key: string;
      period_days?: number;
    };
    const fields: FieldError[] = [];
    if (!b.username?.trim()) fields.push(field('body.username', 'required'));
    if (!b.key?.trim()) fields.push(field('body.key', 'required'));
    if (fields.length) return problem(422, 'validation_failed', fields);
    const folder = b.folder || '/';
    const k = keyAt(d.project, b.environment, folder, b.key);
    if (!k) return problem(404, 'key_not_found');
    if (k.refId) return problem(409, 'key_is_reference');
    if (k.valueType !== 'text') return problem(409, 'key_not_text');
    if (u.role === 'member' && db.memberAccess[d.project] !== 'write')
      return problem(403, 'key_not_writable');
    if (rotatedKeyIds().has(k.id)) return problem(409, 'rotation_exists');
    await delay(400);
    const reason =
      failure(d.host, d.gateway) ?? (b.username.trim() === 'missing' ? 'platform_not_found' : null);
    if (reason) return problem(422, reason, [], answerFor(reason, d.gateway));
    writeRotated(k.id);
    const period = b.period_days || 30;
    const r: MRotation = {
      id: newId(),
      project: d.project,
      database: d.name,
      database_kind: d.kind,
      environment: b.environment,
      folder,
      key: k.key,
      secretId: k.id,
      username: b.username.trim(),
      period_days: period,
      next_at: ahead(period * DAY),
      last_rotated_at: new Date().toISOString(),
      status: 'success',
      created_by: u.username,
      created_at: new Date().toISOString(),
    };
    current().rotations.push(r);
    return HttpResponse.json(rotationView(u, r), { status: 201 });
  }),

  http.patch(`${ORG}/databases/rotations/:id`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = current().rotations.find((x) => x.id === params.id);
    if (!r || !canIn(u, r.project).see) return problem(404, 'not_found');
    if (!canIn(u, r.project).manage) return problem(403, 'forbidden');
    const b = (await request.json()) as { period_days: number; version?: string };
    const refused = staleAnswer(b.version, versionOf(r.period_days));
    if (refused) return refused;
    r.period_days = b.period_days;
    r.next_at = new Date(Date.parse(r.last_rotated_at ?? r.created_at) + b.period_days * DAY).toISOString();
    return HttpResponse.json(rotationView(u, r));
  }),

  http.delete(`${ORG}/databases/rotations/:id`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = current().rotations.find((x) => x.id === params.id);
    if (!r || !canIn(u, r.project).see) return problem(404, 'not_found');
    if (!canIn(u, r.project).manage) return problem(403, 'forbidden');
    current().rotations = current().rotations.filter((x) => x !== r);
    return noContent();
  }),

  http.post(`${ORG}/databases/rotations/:id/run`, async ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = current().rotations.find((x) => x.id === params.id);
    if (!r || !canIn(u, r.project).see) return problem(404, 'not_found');
    if (!canIn(u, r.project).manage) return problem(403, 'forbidden');
    await delay(400);
    const d = findDB(r.project, r.database);
    const reason =
      (d && failure(d.host, d.gateway)) ?? (r.username === 'missing' ? 'platform_not_found' : null);
    if (reason) {
      r.status = 'failure';
      r.error = { code: reason, detail: answerFor(reason, d?.gateway) };
      r.next_at = ahead(HOUR);
      return problem(422, reason, [], answerFor(reason, d?.gateway));
    }
    writeRotated(r.secretId);
    r.status = 'success';
    r.error = undefined;
    r.last_rotated_at = new Date().toISOString();
    r.next_at = ahead(r.period_days * DAY);
    return HttpResponse.json(rotationView(u, r));
  }),

  http.post(`${ORG}/projects/:project/databases/:name/credentials`, async ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const d = load(u, params.project, params.name);
    if (d instanceof Response) return d;
    if (!canIn(u, d.project).request) return problem(403, 'forbidden');
    if (!hasGrant(d)) return problem(409, 'no_dynamic_grant');
    await delay(400);
    const reason = failure(d.host, d.gateway);
    if (reason) return problem(422, reason, [], answerFor(reason, d.gateway));
    const c: MCredential = {
      id: newId(),
      project: d.project,
      database: d.name,
      database_kind: d.kind,
      username: `envark_${randomOf('abcdefghijklmnopqrstuvwxyz0123456789', 12)}`,
      requester: u.username,
      requester_type: 'user',
      requesterId: u.id,
      created_at: new Date().toISOString(),
      expires_at: ahead(HOUR),
      status: 'active',
    };
    current().credentials.push(c);
    const body: NewCredential = {
      ...credentialView(u, c),
      password: newPassword(),
      host: d.host,
      port: d.port,
      dbname: d.database,
    };
    return HttpResponse.json(body, { status: 201 });
  }),

  http.delete(`${ORG}/databases/credentials/:id`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const c = current().credentials.find((x) => x.id === params.id);
    if (!c || !seesCredential(u, c)) return problem(404, 'not_found');
    if (!credentialView(u, c).can.revoke) return problem(403, 'forbidden');
    const d = findDB(c.project, c.database);
    const reason = d && failure(d.host, d.gateway);
    if (reason) {
      c.status = 'failed';
      c.revoked_by = u.username;
      c.error = { code: reason, detail: answerFor(reason, d?.gateway) };
      return noContent();
    }
    current().credentials = current().credentials.filter((x) => x !== c);
    return noContent();
  }),
];
