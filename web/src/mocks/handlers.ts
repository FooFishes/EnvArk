import { delay, HttpResponse, http } from 'msw';
import type {
  ApplyChangesInputBody,
  CompareOutputBody,
  CreateEnvironmentInputBody,
  CreateFolderInputBody,
  CreateProjectInputBody,
  EnvironmentSummary,
  EnvironmentViewBody,
  EventView,
  FieldError,
  HistoryEntry,
  InstanceLimitsOutputBody,
  LoginInputBody,
  MeOutputBody,
  MetaOutputBody,
  OrgAccessOutputBody,
  OrgSettingsOutputBody,
  Problem,
  Project,
  ProjectListBody,
  RevealInputBody,
  RevealOutputBody,
  RollbackChange,
  RollbackEnvironmentInputBody,
  RollbackSecretInputBody,
  SearchResult,
  Secret,
  SecretDetailBody,
  SetLanguageInputBody,
  SetupInputBody,
  UpdateInstanceLimitsInputBody,
  UpdateOrgSettingsInputBody,
} from '@/api/gen/types.gen';
import { isEmail } from '@/lib/email';
import { mcpOn } from './agents';
import { holdChanges, holdRollback, pendingRequestOf } from './approvals';
import { applyWebhooks, certFlags, webhookSetting } from './certs';
import { certsState } from './certsDb';
import { databaseFlags, projectDatabases, rotatedKeyIds, rotatedKeysIn } from './databases';
import {
  ancestors,
  createDB,
  labelOf,
  type MChangeset,
  type MEnv,
  type MKey,
  type MockDB,
  type MUser,
  newId,
  updateKey,
} from './db';
import { recoveryKit } from './kit';
import { kmsFlags, kmsKeys } from './kms';
import { account, userByName } from './membersDb';
import { orgsOf } from './orgs';
import { registrationOpen } from './registration';
import { mockSealed } from './rootKey';
import { checkPasskeyAnswer, hasLogin, identitiesOf, loginPolicy, mayUsePassword, mfaMethods } from './sso';
import { boundTargets } from './sync';
import { staleAnswer, versionOf } from './version';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';
const MODE_KEY = 'envark.mock.mode';

/** Mock state; `localStorage['envark.mock.mode'] = 'fresh'` starts an uninitialized instance. */
export let db: MockDB = createDB(globalThis.localStorage?.getItem(MODE_KEY) !== 'fresh');

export function resetDB(initialized = true) {
  db = createDB(initialized);
  verifiedAt = 0;
  loginFailures = {};
  globalThis.localStorage?.removeItem(SESSION_KEY);
}

/**
 * Failed logins and re-verifications per account, like the server's counter
 * (which also forgets them 15 minutes after the last one). 10 lock the account.
 */
let loginFailures: Record<string, number> = {};
const MAX_LOGIN_FAILURES = 10;

/** Enabled, with an allowed password or identity, like the server counts. */
const canLogIn = (u: MUser) => !account(u).disabled && hasLogin(u);

const isLocked = (username: string) => (loginFailures[username.toLowerCase()] ?? 0) >= MAX_LOGIN_FAILURES;

/** Counts a failure and returns the new count. */
function countFailure(username: string): number {
  const k = username.toLowerCase();
  loginFailures[k] = (loginFailures[k] ?? 0) + 1;
  return loginFailures[k];
}

const clearFailures = (username: string) => delete loginFailures[username.toLowerCase()];

/** When the user last proved their identity (login or reauth); deletes of projects and environments need it within 10 minutes. */
let verifiedAt = 0;
/** The email change that waits for its code. */
let emailChange: { user: string; email: string } | undefined;
const REAUTH_WINDOW = 10 * 60_000;

export function requireRecentAuth(): Response | null {
  return Date.now() - verifiedAt > REAUTH_WINDOW ? problem(403, 'reauth_required') : null;
}

/** Records that the user just proved their identity (login, second factor or reauth). */
export function markVerified() {
  verifiedAt = Date.now();
}

const ALL_SETTINGS = [
  'members.users',
  'members.groups',
  'members.roles',
  'members.machine',
  'members.policies',
  'members.jit',
  'secrets.projects',
  'secrets.file_size_limit',
  'certificates.hosted',
  'certificates.expiry_reminders',
  'certificates.private_ca',
  'sync.targets',
  'sync.databases',
  'sync.gateways',
  'kms.signing_keys',
  'audit.logs',
];

function problem(status: number, code: string, fields: FieldError[] = [], detail?: string) {
  const body: Problem = { status, code, title: code, detail, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function session(): { user: MUser; pending: boolean } | null {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return null;
  const pending = raw.startsWith('pending:');
  const user = db.users.find((u) => u.username === raw.replace('pending:', ''));
  return user ? { user, pending } : null;
}

function requireUser(): MUser | Response {
  const s = session();
  if (!s) return problem(401, 'unauthenticated');
  if (s.pending) return problem(401, 'mfa_required');
  return s.user;
}

function permissions(u: MUser): Record<string, string> {
  const out: Record<string, string> = {};
  if (u.role === 'org_admin') for (const k of ALL_SETTINGS) out[k] = 'edit';
  if (u.role === 'auditor') for (const k of ALL_SETTINGS) out[k] = 'view';
  if (u.instanceAdmin)
    for (const k of [
      'instance.root_key',
      'instance.backup',
      'instance.idp',
      'instance.registration',
      'instance.admins',
      'instance.limits',
      'instance.mail',
      'instance.mcp',
      'instance.github',
      'instance.audit',
    ])
      out[k] = 'edit';
  return out;
}

/** Key access in the mock: admins everything, members per project, auditors nothing. */
function keyAccess(u: MUser, projectName: string): 'write' | 'read' | 'none' {
  if (u.role === 'org_admin') return 'write';
  if (u.role === 'member') return db.memberAccess[projectName] ?? 'none';
  return 'none';
}

function canSeeProject(u: MUser, name: string) {
  return keyAccess(u, name) !== 'none' || Boolean(permissions(u)['secrets.projects']);
}

export function audit(
  actor: string,
  action: string,
  resourceType: string,
  resource: string,
  detail: Record<string, unknown> = {},
) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: 'user',
    actor,
    action,
    resourceType,
    resource,
    result: action === 'auth.login_failed' ? 'failure' : 'success',
    ip: '127.0.0.1',
    detail,
  });
}

export function liveKeys(envId: string) {
  return db.keys.filter((k) => k.envId === envId && !k.deleted);
}

function envSummary(e: MEnv): EnvironmentSummary {
  return {
    name: e.name,
    color: e.color as EnvironmentSummary['color'],
    protected: e.protected,
    key_count: liveKeys(e.id).length,
  };
}

function findProject(name: string) {
  return db.projects.find((p) => p.name === name);
}

export function findEnv(projectName: string, envName: string) {
  const p = findProject(projectName);
  const e = p && db.envs.find((x) => x.projectId === p.id && x.name === envName);
  return p && e ? { p, e } : null;
}

function locate(k: MKey) {
  const e = db.envs.find((x) => x.id === k.envId);
  const p = db.projects.find((x) => x.id === e?.projectId);
  return { e, p };
}

function describe(u: MUser, k: MKey): Secret {
  const { p } = locate(k);
  const access = keyAccess(u, p?.name ?? '');
  let ref: Secret['ref'];
  if (k.refLabel) {
    const src = db.keys.find((x) => x.id === k.refId);
    const loc = src ? locate(src) : null;
    const [project = '', environment = '', key = ''] = k.refLabel.split('.');
    ref = {
      label: k.refLabel,
      secret_id: k.refId,
      project: loc?.p?.name ?? project,
      environment: loc?.e?.name ?? environment,
      folder: src?.folder ?? '',
      key: src?.key ?? key,
      broken: !src || src.deleted,
    };
  }
  const rotated = rotatedKeyIds().has(k.id);
  return {
    id: k.id,
    folder: k.folder,
    key: k.key,
    version: k.version,
    value_type: k.valueType,
    file_name: k.fileName,
    size:
      k.valueType === 'file'
        ? Math.floor((k.value.length * 3) / 4)
        : new TextEncoder().encode(k.value).length,
    updated: { at: k.updatedAt, by: k.updatedBy },
    ref,
    referrer_count: db.keys.filter((x) => x.refId === k.id && !x.deleted).length,
    rotated: rotated || undefined,
    can: {
      read: access !== 'none',
      write: access === 'write' && !rotated,
      delete: access === 'write' && !rotated,
      rollback: access === 'write' && !rotated,
    },
  };
}

function projectBody(u: MUser, name: string): Project | null {
  const p = findProject(name);
  if (!p || !canSeeProject(u, name)) return null;
  const admin = u.role === 'org_admin';
  return {
    id: p.id,
    name: p.name,
    display_name: p.displayName,
    description: p.description,
    created_at: p.createdAt,
    environments: db.envs.filter((e) => e.projectId === p.id).map(envSummary),
    can: {
      update: admin,
      delete: admin,
      manage_environments: admin || keyAccess(u, name) === 'write',
    },
    version: versionOf(p.displayName, p.description),
  };
}

const refPattern = /^\$\{([a-z0-9][a-z0-9-]*)\.([a-z0-9][a-z0-9-]*)\.([A-Za-z_][A-Za-z0-9_]*)\}$/;
const keyPattern = /^[A-Za-z_][A-Za-z0-9_]*$/;
const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;

let pendingSetup: { id: string; fingerprint: string } | null = null;

/** One-time share links made in this session: token → the key version shared. */
const shareLinks = new Map<string, { keyId: string; version: number; by: string; expires: string }>();

export const handlers = [
  // Instance ---------------------------------------------------------------
  http.get(`${API}/meta`, () =>
    HttpResponse.json<MetaOutputBody>({
      version: 'dev (mock)',
      api_version: 1,
      initialized: db.initialized,
      sealed: mockSealed(),
      capabilities: [
        'secrets',
        'secret_references',
        'audit',
        'org_settings',
        'orgs',
        'members',
        'backup',
        'machine_identities',
        'certificates',
        'mail',
        'sso',
        'cli',
        'instance_audit',
        'sync',
        'kms',
        'approvals',
        'private_ca',
        'databases',
        'jit',
        'root_key',
        'gateways',
        'instance_admins',
        'instance_limits',
        'registration',
        'mcp',
        'github_app',
      ],
      registration: registrationOpen(),
      mcp: mcpOn(),
    }),
  ),
  http.post(`${API}/setup/recovery-kit`, async ({ request }) => {
    await delay(300);
    if (db.initialized) return problem(409, 'already_initialized');
    pendingSetup = { id: newId(), fingerprint: 'SHA256:9c41 7ad2 03fe 6b18' };
    return HttpResponse.json({
      setup_id: pendingSetup.id,
      fingerprint: pendingSetup.fingerprint,
      file_name: 'envark-recovery-kit.txt',
      content: recoveryKit(request, pendingSetup.fingerprint, 'MOCK-ABCD-EFGH-IJKL-MNOP'),
    });
  }),
  http.post(`${API}/setup`, async ({ request }) => {
    const body = (await request.json()) as SetupInputBody;
    if (db.initialized) return problem(409, 'already_initialized');
    if (!pendingSetup || body.setup_id !== pendingSetup.id) return problem(409, 'setup_expired');
    if (body.admin.password.length < 10)
      return problem(422, 'validation_failed', [
        { location: 'body.admin.password', code: 'password_too_short' },
      ]);
    const email = (body.admin.email ?? '').trim();
    if (email && !isEmail(email))
      return problem(422, 'validation_failed', [{ location: 'body.admin.email', code: 'invalid_email' }]);
    db = createDB(true);
    globalThis.localStorage?.setItem(MODE_KEY, 'ready');
    const admin = db.users[0];
    if (admin) {
      admin.username = body.admin.username;
      admin.email = email || null;
      admin.emailVerified = false;
    }
    db.org.name = body.org_name;
    return new HttpResponse(null, { status: 204 });
  }),

  // Auth -------------------------------------------------------------------
  http.post(`${API}/auth/login`, async ({ request }) => {
    await delay(250);
    const body = (await request.json()) as LoginInputBody;
    const name = body.username.trim();
    // A verified email stands for the username.
    const u =
      db.users.find((x) => x.username === name) ??
      db.users.find((x) => x.emailVerified && x.email?.toLowerCase() === name.toLowerCase());
    if (isLocked(u?.username ?? name)) return problem(429, 'rate_limited');
    if (!u?.password || u.password !== body.password || account(u).disabled) {
      countFailure(u?.username ?? name);
      audit(body.username, 'auth.login_failed', 'user', body.username);
      return problem(401, 'invalid_credentials');
    }
    if (!mayUsePassword(u)) return problem(403, 'login_method_disabled');
    const methods = mfaMethods(u);
    localStorage.setItem(SESSION_KEY, methods.length ? `pending:${u.username}` : u.username);
    if (!methods.length) {
      clearFailures(u.username);
      verifiedAt = Date.now();
      audit(u.username, 'auth.login', 'user', u.username);
    }
    return HttpResponse.json({ mfa_required: methods.length > 0, mfa_methods: methods });
  }),
  http.post(`${API}/auth/login/totp`, async ({ request }) => {
    const s = session();
    if (!s) return problem(401, 'unauthenticated');
    if (isLocked(s.user.username)) {
      localStorage.removeItem(SESSION_KEY);
      return problem(429, 'rate_limited');
    }
    const { code } = (await request.json()) as { code: string };
    if (code !== '123456') {
      // Like the server: the wrong code that reaches the limit ends the waiting login.
      if (countFailure(s.user.username) >= MAX_LOGIN_FAILURES) {
        localStorage.removeItem(SESSION_KEY);
        return problem(429, 'account_locked');
      }
      return problem(422, 'validation_failed', [{ location: 'body.code', code: 'invalid_mfa_code' }]);
    }
    clearFailures(s.user.username);
    localStorage.setItem(SESSION_KEY, s.user.username);
    verifiedAt = Date.now();
    audit(s.user.username, 'auth.login', 'user', s.user.username);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post(`${API}/auth/logout`, () => {
    localStorage.removeItem(SESSION_KEY);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post(`${API}/auth/reauth`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    // Like the server: wrong answers count with failed logins; the one that
    // reaches the limit ends this session.
    if (isLocked(u.username)) return problem(429, 'rate_limited');
    const body = (await request.json()) as { password?: string; code?: string; passkey?: unknown };
    let wrong = false;
    if (body.passkey) {
      const refused = checkPasskeyAnswer(u, 'reauth', body.passkey);
      // An expired challenge is not a wrong Passkey.
      if (refused && refused.status !== 401) return refused;
      wrong = refused !== null;
    } else {
      const byPassword = Boolean(u.password) && body.password === u.password;
      const byCode = u.totp && body.code === '123456';
      wrong = !byPassword && !byCode;
    }
    if (wrong) {
      const locked = countFailure(u.username) >= MAX_LOGIN_FAILURES;
      audit(
        u.username,
        'auth.login_failed',
        'user',
        u.username,
        locked ? { reauth: true, locked } : { reauth: true },
      );
      if (!locked) return problem(401, 'invalid_credentials');
      localStorage.removeItem(SESSION_KEY);
      return problem(429, 'account_locked');
    }
    clearFailures(u.username);
    verifiedAt = Date.now();
    return new HttpResponse(null, { status: 204 });
  }),
  http.get(`${API}/me`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return HttpResponse.json<MeOutputBody>({
      user: {
        id: u.id,
        username: u.username,
        display_name: u.displayName,
        email: u.email,
        email_verified: u.emailVerified,
        is_instance_admin: u.instanceAdmin,
        totp_enabled: u.totp,
        passkey_enabled: mfaMethods(u).includes('passkey'),
        has_password: Boolean(u.password),
        current_password_required: Boolean(u.password),
        reauth_required: requireRecentAuth() !== null,
        identities: identitiesOf(u),
        language: u.language,
      },
      orgs: orgsOf(u),
    });
  }),
  http.post(`${API}/me/password`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const body = (await request.json()) as { current?: string; new: string };
    if (!loginPolicy().password && !u.instanceAdmin) return problem(403, 'login_method_disabled');
    if (!u.password) {
      const stale = requireRecentAuth();
      if (stale) return stale;
    } else if (body.current !== u.password)
      return problem(422, 'validation_failed', [{ location: 'body.current', code: 'invalid_credentials' }]);
    if (body.new.length < 10)
      return problem(422, 'validation_failed', [{ location: 'body.new', code: 'password_too_short' }]);
    u.password = body.new;
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete(`${API}/me/password`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    if (!u.password) return problem(404, 'not_found');
    if (u.instanceAdmin) return problem(409, 'admin_password_required');
    if (!hasLogin(u, 'password')) return problem(409, 'last_login_method');
    u.password = '';
    return new HttpResponse(null, { status: 204 });
  }),
  http.put(`${API}/me/language`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    u.language = ((await request.json()) as SetLanguageInputBody).language;
    return new HttpResponse(null, { status: 204 });
  }),
  // Like internal/identity/email.go. The mock mails nothing, so it needs no
  // mail server; the code is always 123456.
  http.post(`${API}/me/email/code`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const email = ((await request.json()) as { email: string }).email.trim();
    if (!isEmail(email))
      return problem(422, 'validation_failed', [{ location: 'body.email', code: 'invalid_email' }]);
    const stale = requireRecentAuth();
    if (stale) return stale;
    emailChange = { user: u.id, email };
    return new HttpResponse(null, { status: 204 });
  }),
  http.put(`${API}/me/email`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (emailChange?.user !== u.id) return problem(409, 'email_code_expired');
    const { email } = emailChange;
    if (((await request.json()) as { code: string }).code !== '123456')
      return problem(422, 'validation_failed', [{ location: 'body.code', code: 'invalid_email_code' }]);
    const same = (x: string | null) => x?.toLowerCase() === email.toLowerCase();
    if (db.users.some((x) => x.id !== u.id && x.emailVerified && same(x.email)))
      return problem(409, 'email_in_use');
    emailChange = undefined;
    audit(u.username, 'member.email_change', 'user', u.username, {
      from_email: u.email ?? '',
      to_email: email,
    });
    u.email = email;
    u.emailVerified = true;
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete(`${API}/me/email`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    emailChange = undefined;
    if (u.email)
      audit(u.username, 'member.email_change', 'user', u.username, { from_email: u.email, to_email: '' });
    u.email = null;
    u.emailVerified = false;
    return new HttpResponse(null, { status: 204 });
  }),
  http.post(`${API}/me/totp`, () =>
    HttpResponse.json({
      secret: 'JBSWY3DPEHPK3PXP',
      uri: 'otpauth://totp/EnvArk:alice?secret=JBSWY3DPEHPK3PXP&issuer=EnvArk',
    }),
  ),
  http.post(`${API}/me/totp/confirm`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const { code } = (await request.json()) as { code: string };
    if (code !== '123456')
      return problem(422, 'validation_failed', [{ location: 'body.code', code: 'invalid_mfa_code' }]);
    u.totp = true;
    return new HttpResponse(null, { status: 204 });
  }),
  http.delete(`${API}/me/totp`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    u.totp = false;
    return new HttpResponse(null, { status: 204 });
  }),

  // Organization -----------------------------------------------------------
  http.get(`${API}/orgs/:org`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (params.org !== db.org.slug) return problem(404, 'not_found');
    return HttpResponse.json<OrgAccessOutputBody>({
      slug: db.org.slug,
      name: db.org.name,
      permissions: permissions(u),
    });
  }),
  http.get(`${API}/orgs/:org/settings`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return HttpResponse.json<OrgSettingsOutputBody>(settingsBody(u));
  }),
  http.patch(`${API}/orgs/:org/settings`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (u.role !== 'org_admin') return problem(403, 'forbidden');
    const body = (await request.json()) as UpdateOrgSettingsInputBody;
    const refused = staleAnswer(body.version, orgSettingsVersion());
    if (refused) return refused;
    // Like the server: reminder points are 1 to 365 days.
    const badDay = (body.expiry_reminders ?? []).findIndex((d) => !Number.isInteger(d) || d < 1 || d > 365);
    if (badDay >= 0)
      return problem(422, 'validation_failed', [
        { location: `body.expiry_reminders[${badDay}]`, code: 'out_of_range' },
      ]);
    if (body.file_size_limit !== undefined && body.file_size_limit > fileMax())
      return problem(422, 'validation_failed', [
        { location: 'body.file_size_limit', code: 'above_instance_max' },
      ]);
    if (body.file_size_limit !== undefined) db.org.fileSizeLimit = body.file_size_limit;
    if (body.expiry_reminders)
      db.org.expiryReminders = [...new Set(body.expiry_reminders)].sort((a, b) => b - a);
    if (body.expiry_webhooks) {
      const bad = applyWebhooks(body.expiry_webhooks);
      if (bad) return bad;
    }
    for (const r of body.reset ?? []) {
      if (r === 'file_size_limit') db.org.fileSizeLimit = null;
      if (r === 'expiry_reminders') db.org.expiryReminders = null;
      if (r === 'expiry_webhooks') applyWebhooks([]);
    }
    audit(u.username, 'settings.update', 'org', db.org.name);
    return HttpResponse.json<OrgSettingsOutputBody>(settingsBody(u));
  }),

  // Audit ------------------------------------------------------------------
  http.get(`${API}/orgs/:org/audit`, ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!permissions(u)['audit.logs']) return problem(403, 'forbidden');
    const rows = db.audit.filter(inOrgLog);
    return auditPage(new URL(request.url).searchParams, rows, [...new Set(rows.map((a) => a.action))]);
  }),
  http.get(`${API}/orgs/:org/audit/export`, ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return auditExport(new URL(request.url).searchParams, db.audit.filter(inOrgLog), 'envark-audit.csv');
  }),
  // 实例审计: instance administrators only.
  http.get(`${API}/instance/audit`, ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!permissions(u)['instance.audit']) return problem(403, 'forbidden');
    return auditPage(new URL(request.url).searchParams, db.audit.filter(inInstanceLog), INSTANCE_ACTIONS);
  }),
  http.get(`${API}/instance/audit/export`, ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!permissions(u)['instance.audit']) return problem(403, 'forbidden');
    return auditExport(
      new URL(request.url).searchParams,
      db.audit.filter(inInstanceLog),
      'envark-instance-audit.csv',
    );
  }),

  // Projects ---------------------------------------------------------------
  http.get(`${API}/orgs/:org/projects`, async () => {
    await delay(150);
    const u = requireUser();
    if (u instanceof Response) return u;
    const body: ProjectListBody = {
      can_create: u.role === 'org_admin',
      projects: db.projects
        .filter((p) => canSeeProject(u, p.name))
        .map((p) => {
          const envs = db.envs.filter((e) => e.projectId === p.id);
          const sets = db.changesets
            .filter((c) => envs.some((e) => e.id === c.envId))
            .sort((a, b) => b.at.localeCompare(a.at));
          const own = new Set(db.keys.filter((k) => envs.some((e) => e.id === k.envId)).map((k) => k.id));
          const referrers = new Set(
            db.keys
              .filter((k) => !k.deleted && k.refId && own.has(k.refId))
              .map((k) => locate(k).p?.id)
              .filter((id) => id !== p.id),
          );
          return {
            id: p.id,
            name: p.name,
            display_name: p.displayName,
            description: p.description,
            environments: envs.map(envSummary),
            key_count: envs.reduce((n, e) => n + liveKeys(e.id).length, 0),
            last_change: sets[0] ? { at: sets[0].at, by: sets[0].by } : undefined,
            referrer_count: referrers.size,
            ...kmsFlags(u, p.name),
            ...certFlags(u, p.name),
            ...databaseFlags(u, p.name),
          };
        }),
    };
    return HttpResponse.json(body);
  }),
  http.post(`${API}/orgs/:org/projects`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (u.role !== 'org_admin') return problem(403, 'forbidden');
    const body = (await request.json()) as CreateProjectInputBody;
    if (!namePattern.test(body.name))
      return problem(422, 'validation_failed', [{ location: 'body.name', code: 'invalid_name' }]);
    if (findProject(body.name))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    const p = {
      id: newId(),
      name: body.name,
      displayName: body.display_name?.trim() ?? '',
      description: body.description ?? '',
      createdAt: new Date().toISOString(),
    };
    db.projects.push(p);
    for (const e of body.environments) {
      db.envs.push({
        id: newId(),
        projectId: p.id,
        name: e.name,
        color: e.color,
        protected: false,
        folders: new Set(['/']),
      });
    }
    audit(u.username, 'project.create', 'project', p.name);
    return HttpResponse.json(projectBody(u, p.name), { status: 201 });
  }),
  http.get(`${API}/orgs/:org/projects/:project`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const body = projectBody(u, String(params.project));
    return body ? HttpResponse.json(body) : problem(404, 'not_found');
  }),
  http.patch(`${API}/orgs/:org/projects/:project`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const p = findProject(String(params.project));
    if (!p) return problem(404, 'not_found');
    const body = (await request.json()) as { display_name?: string; description?: string; version?: string };
    const refused = staleAnswer(body.version, versionOf(p.displayName, p.description));
    if (refused) return refused;
    if (body.display_name !== undefined) p.displayName = body.display_name.trim();
    if (body.description !== undefined) p.description = body.description;
    return HttpResponse.json(projectBody(u, p.name));
  }),
  http.delete(`${API}/orgs/:org/projects/:project`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const p = findProject(String(params.project));
    if (!p) return problem(404, 'not_found');
    if (u.role !== 'org_admin') return problem(403, 'forbidden');
    if (db.envs.some((e) => e.projectId === p.id && e.protected))
      return problem(409, 'environment_protected');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const bound = boundTargets(p.name);
    if (bound.length)
      return problem(409, 'sync_targets_bound', [], `sync targets are bound here: ${bound.join(', ')}`);
    const conns = projectDatabases(p.name);
    if (conns.length) return problem(409, 'databases_bound', [], `database connections: ${conns.join(', ')}`);
    const envIds = new Set(db.envs.filter((e) => e.projectId === p.id).map((e) => e.id));
    db.keys = db.keys.filter((k) => !envIds.has(k.envId));
    db.envs = db.envs.filter((e) => !envIds.has(e.id));
    db.projects = db.projects.filter((x) => x.id !== p.id);
    audit(u.username, 'project.delete', 'project', p.name);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get(`${API}/orgs/:org/projects/:project/compare`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const p = findProject(String(params.project));
    if (!p) return problem(404, 'not_found');
    const envs = db.envs.filter((e) => e.projectId === p.id);
    const rows = new Map<string, { folder: string; key: string; present: string[] }>();
    for (const e of envs) {
      for (const k of liveKeys(e.id)) {
        const id = `${k.folder}\u0000${k.key}`;
        const row = rows.get(id) ?? { folder: k.folder, key: k.key, present: [] };
        row.present.push(e.name);
        rows.set(id, row);
      }
    }
    const body: CompareOutputBody = {
      environments: envs.map(envSummary),
      rows: [...rows.values()].sort((a, b) => a.folder.localeCompare(b.folder) || a.key.localeCompare(b.key)),
    };
    return HttpResponse.json(body);
  }),

  // Environments -----------------------------------------------------------
  http.post(`${API}/orgs/:org/projects/:project/environments`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const p = findProject(String(params.project));
    if (!p) return problem(404, 'not_found');
    if (!projectBody(u, p.name)?.can.manage_environments) return problem(403, 'forbidden');
    const body = (await request.json()) as CreateEnvironmentInputBody;
    if (!namePattern.test(body.name))
      return problem(422, 'validation_failed', [{ location: 'body.name', code: 'invalid_name' }]);
    if (db.envs.some((e) => e.projectId === p.id && e.name === body.name)) {
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    }
    const e: MEnv = {
      id: newId(),
      projectId: p.id,
      name: body.name,
      color: body.color,
      protected: false,
      folders: new Set(['/']),
    };
    db.envs.push(e);
    if (body.copy_from) {
      const src = db.envs.find((x) => x.projectId === p.id && x.name === body.copy_from);
      if (src) {
        for (const f of src.folders) e.folders.add(f);
        const at = new Date().toISOString();
        const cs: MChangeset = {
          id: newId(),
          envId: e.id,
          kind: 'edit',
          at,
          by: u.username,
          rollbackTo: null,
          items: [],
        };
        for (const k of liveKeys(src.id)) {
          const nk: MKey = {
            id: newId(),
            envId: e.id,
            folder: k.folder,
            key: k.key,
            version: 1,
            valueType: 'text',
            value: '',
            fileName: null,
            refId: null,
            refLabel: null,
            deleted: false,
            updatedAt: at,
            updatedBy: u.username,
            versions: [],
          };
          nk.versions.push({
            version: 1,
            op: 'create',
            key: nk.key,
            valueType: 'text',
            value: '',
            fileName: null,
            refId: null,
            refLabel: null,
            at,
            by: u.username,
            changesetId: cs.id,
          });
          cs.items.push({ secretId: nk.id, op: 'create', version: 1, key: nk.key, folder: nk.folder });
          db.keys.push(nk);
        }
        if (cs.items.length) db.changesets.push(cs);
      }
    }
    audit(u.username, 'environment.create', 'environment', `${p.name}/${e.name}`);
    return HttpResponse.json(envSummary(e), { status: 201 });
  }),
  http.get(`${API}/orgs/:org/projects/:project/environments/:env`, async ({ params }) => {
    await delay(120);
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    const { p, e } = found;
    const access = keyAccess(u, p.name);
    const keys = access === 'none' ? [] : liveKeys(e.id);
    const body: EnvironmentViewBody = {
      environment: envSummary(e),
      folders: [...e.folders].sort().map((path) => ({
        path,
        key_count: keys.filter((k) => k.folder === path).length,
        can: { write: access === 'write', delete: access === 'write' && path !== '/' },
      })),
      secrets: keys
        .sort((a, b) => a.folder.localeCompare(b.folder) || a.key.localeCompare(b.key))
        .map((k) => ({ ...describe(u, k), pending_request: pendingRequestOf(k.id) })),
      can: { rollback: access === 'write', delete: u.role === 'org_admin' || access === 'write' },
      file_size_limit: orgFileLimit().value,
    };
    return HttpResponse.json(body);
  }),
  http.delete(`${API}/orgs/:org/projects/:project/environments/:env`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    if (keyAccess(u, found.p.name) !== 'write') return problem(403, 'forbidden');
    if (found.e.protected) return problem(409, 'environment_protected');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const bound = boundTargets(found.p.name, found.e.name);
    if (bound.length)
      return problem(409, 'sync_targets_bound', [], `sync targets are bound here: ${bound.join(', ')}`);
    const rotated = rotatedKeysIn(found.e.id);
    if (rotated.length)
      return problem(409, 'rotations_bound', [], `keys under automatic rotation: ${rotated.join(', ')}`);
    db.keys = db.keys.filter((k) => k.envId !== found.e.id);
    db.envs = db.envs.filter((x) => x.id !== found.e.id);
    audit(u.username, 'environment.delete', 'environment', `${found.p.name}/${found.e.name}`);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post(`${API}/orgs/:org/projects/:project/environments/:env/folders`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    if (keyAccess(u, found.p.name) !== 'write') return problem(403, 'forbidden');
    const body = (await request.json()) as CreateFolderInputBody;
    if (!found.e.folders.has(body.parent))
      return problem(422, 'validation_failed', [{ location: 'body.parent', code: 'folder_not_found' }]);
    if (!namePattern.test(body.name))
      return problem(422, 'validation_failed', [{ location: 'body.name', code: 'invalid_name' }]);
    const path = `${body.parent === '/' ? '' : body.parent}/${body.name}`;
    if (found.e.folders.has(path))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    found.e.folders.add(path);
    return HttpResponse.json({ path, key_count: 0, can: { write: true, delete: true } }, { status: 201 });
  }),
  http.delete(`${API}/orgs/:org/projects/:project/environments/:env/folders`, ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    const path = new URL(request.url).searchParams.get('path') ?? '';
    const inside = (f: string) => f === path || f.startsWith(`${path}/`);
    const keys = liveKeys(found.e.id).filter((k) => inside(k.folder));
    if (keys.length) {
      const at = new Date().toISOString();
      const cs: MChangeset = {
        id: newId(),
        envId: found.e.id,
        kind: 'edit',
        at,
        by: u.username,
        rollbackTo: null,
        items: [],
      };
      db.changesets.push(cs);
      for (const k of keys) updateKey(db, k, { deleted: true }, u.username, at, 'delete', cs);
    }
    for (const f of [...found.e.folders]) if (inside(f)) found.e.folders.delete(f);
    return HttpResponse.json({ deleted_keys: keys.length });
  }),
  http.post(`${API}/orgs/:org/projects/:project/environments/:env/changes`, async ({ params, request }) => {
    await delay(300);
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    if (keyAccess(u, found.p.name) !== 'write') return problem(403, 'forbidden');
    const body = (await request.json()) as ApplyChangesInputBody;
    if (found.e.protected) return holdChanges(u, found.p.name, found.e, body);
    return applyChanges(u, found.p.name, found.e, body);
  }),
  http.get(`${API}/orgs/:org/projects/:project/environments/:env/history`, ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    const q = new URL(request.url).searchParams;
    const before = q.get('before');
    const limit = Number(q.get('limit') ?? 50);
    const sets = db.changesets
      .filter((c) => c.envId === found.e.id && (!before || c.at < before))
      .sort((a, b) => b.at.localeCompare(a.at));
    const entries: HistoryEntry[] = sets.slice(0, limit).map((c) => ({
      id: c.id,
      kind: c.kind,
      at: c.at,
      by: c.by,
      rollback_to: c.rollbackTo,
      items: c.items.map((i) => ({
        secret_id: i.secretId,
        folder: i.folder,
        key: i.key,
        op: i.op,
        version: i.version,
      })),
      hidden: 0,
    }));
    return HttpResponse.json({ entries, more: sets.length > limit });
  }),
  http.get(`${API}/orgs/:org/projects/:project/environments/:env/rollback`, ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    const at = new URL(request.url).searchParams.get('at') ?? '';
    return HttpResponse.json({ changes: planRollback(found.e, at).map((s) => s.change) });
  }),
  http.post(`${API}/orgs/:org/projects/:project/environments/:env/rollback`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const found = findEnv(String(params.project), String(params.env));
    if (!found) return problem(404, 'not_found');
    const body = (await request.json()) as RollbackEnvironmentInputBody;
    const steps = planRollback(found.e, body.at);
    if (!steps.length) return HttpResponse.json({ changeset_id: null, changed: 0 });
    if (found.e.protected)
      return holdRollback(
        u,
        found.p.name,
        found.e,
        { at: body.at, note: body.note },
        { changed: steps.length },
      );
    const now = new Date().toISOString();
    const cs: MChangeset = {
      id: newId(),
      envId: found.e.id,
      kind: 'rollback',
      at: now,
      by: u.username,
      rollbackTo: body.at,
      items: [],
    };
    db.changesets.push(cs);
    for (const s of steps) {
      if (s.change.change === 'delete') {
        updateKey(db, s.key, { deleted: true }, u.username, now, 'delete', cs);
      } else if (s.target) {
        for (const f of ancestors(s.key.folder)) found.e.folders.add(f);
        restore(s.key, s.target, u.username, now, cs);
      }
    }
    audit(u.username, 'environment.rollback', 'environment', `${found.p.name}/${found.e.name}`, {
      at: body.at,
      changed: steps.length,
    });
    return HttpResponse.json({ changeset_id: cs.id, changed: steps.length });
  }),

  // Keys -------------------------------------------------------------------
  http.get(`${API}/orgs/:org/secrets/:secret`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const k = db.keys.find((x) => x.id === params.secret);
    if (!k) return problem(404, 'not_found');
    const { p, e } = locate(k);
    const body: SecretDetailBody = {
      project: p?.name ?? '',
      environment: e?.name ?? '',
      deleted: k.deleted,
      secret: describe(u, k),
      versions: [...k.versions].reverse().map((v) => ({
        version: v.version,
        op: v.op,
        key: v.key,
        value_type: v.valueType,
        file_name: v.fileName,
        size: v.value.length,
        ref_label: v.refLabel,
        at: v.at,
        by: v.by,
      })),
      referrers: db.keys
        .filter((x) => x.refId === k.id && !x.deleted)
        .map((x) => {
          const loc = locate(x);
          return {
            secret_id: x.id,
            project: loc.p?.name ?? '',
            environment: loc.e?.name ?? '',
            folder: x.folder,
            key: x.key,
          };
        }),
    };
    return HttpResponse.json(body);
  }),
  http.post(`${API}/orgs/:org/secrets/:secret/reveal`, async ({ params, request }) => {
    await delay(120);
    const u = requireUser();
    if (u instanceof Response) return u;
    const k = db.keys.find((x) => x.id === params.secret);
    if (!k) return problem(404, 'not_found');
    const { p, e } = locate(k);
    if (keyAccess(u, p?.name ?? '') === 'none') return problem(403, 'forbidden');
    const body = (await request.json()) as RevealInputBody;
    const v = body.version ? k.versions.find((x) => x.version === body.version) : k.versions.at(-1);
    if (!v) return problem(404, 'not_found');
    let value = v.value;
    let type = v.valueType;
    let fileName = v.fileName;
    if (v.refId || v.refLabel) {
      const src = db.keys.find((x) => x.id === v.refId);
      if (!src || src.deleted) return problem(409, 'ref_invalid');
      value = src.value;
      type = src.valueType;
      fileName = src.fileName;
    }
    audit(
      u.username,
      'secret.read',
      'secret',
      `${p?.name}/${e?.name}:${k.folder === '/' ? '' : k.folder}/${k.key}`,
      {
        purpose: body.purpose,
        version: v.version,
      },
    );
    const out: RevealOutputBody = {
      version: v.version,
      value_type: type,
      value: type === 'file' ? null : value,
      file: type === 'file' ? value : undefined,
      file_name: fileName,
      ref_label: v.refLabel,
    };
    return HttpResponse.json(out);
  }),
  http.get(`${API}/instance/limits`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    return HttpResponse.json<InstanceLimitsOutputBody>(limitsBody());
  }),
  http.patch(`${API}/instance/limits`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const body = (await request.json()) as UpdateInstanceLimitsInputBody;
    const refused = staleAnswer(body.version, limitsVersion());
    if (refused) return refused;
    const badDay = (body.expiry_reminders ?? []).findIndex((d) => !Number.isInteger(d) || d < 1 || d > 365);
    if (badDay >= 0)
      return problem(422, 'validation_failed', [
        { location: `body.expiry_reminders[${badDay}]`, code: 'out_of_range' },
      ]);
    const next = { ...db.limits };
    if (body.file_size_default !== undefined) next.fileDefault = body.file_size_default;
    if (body.file_size_max !== undefined) next.fileMax = body.file_size_max;
    if (body.expiry_reminders) next.reminders = [...new Set(body.expiry_reminders)].sort((a, b) => b - a);
    for (const r of body.reset ?? []) {
      if (r === 'file_size_default') next.fileDefault = null;
      if (r === 'file_size_max') next.fileMax = null;
      if (r === 'expiry_reminders') next.reminders = null;
    }
    if (next.fileDefault !== null && next.fileDefault > (next.fileMax ?? BUILTIN_FILE_MAX))
      return problem(422, 'validation_failed', [{ location: 'body.file_size_default', code: 'above_max' }]);
    db.limits = next;
    audit(u.username, 'instance.limits_update', 'instance', 'limits');
    return HttpResponse.json<InstanceLimitsOutputBody>(limitsBody());
  }),
  http.get(`${API}/instance/admins`, async () => {
    await delay(80);
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const admins = db.users
      .filter((x) => x.instanceAdmin)
      .sort((a, b) => a.username.localeCompare(b.username))
      .map((x) => ({
        id: x.id,
        username: x.username,
        display_name: x.displayName,
        email: x.email ?? undefined,
        disabled: account(x).disabled,
        can_log_in: canLogIn(x),
        you: x.id === u.id,
      }));
    return HttpResponse.json({ admins });
  }),
  http.post(`${API}/instance/admins`, async ({ request }) => {
    await delay(120);
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const { username } = (await request.json()) as { username: string };
    const target = userByName(username);
    if (!target)
      return problem(422, 'validation_failed', [
        { location: 'body.username', code: 'not_found', message: '' },
      ]);
    if (account(target).disabled)
      return problem(422, 'validation_failed', [
        { location: 'body.username', code: 'user_disabled', message: '' },
      ]);
    if (!target.instanceAdmin) {
      target.instanceAdmin = true;
      audit(u.username, 'instance.admin_grant', 'user', target.username, {});
    }
    return new HttpResponse(null, { status: 201 });
  }),
  http.delete(`${API}/instance/admins/:user`, async ({ params }) => {
    await delay(120);
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const target = userByName(String(params.user));
    if (!target?.instanceAdmin) return problem(404, 'not_found');
    const active = db.users.filter((x) => x.instanceAdmin && canLogIn(x)).length;
    if (canLogIn(target) && active <= 1) return problem(409, 'last_instance_admin');
    target.instanceAdmin = false;
    audit(u.username, 'instance.admin_revoke', 'user', target.username, {});
    return new HttpResponse(null, { status: 204 });
  }),
  http.get(`${API}/orgs/:org/search`, async ({ request }) => {
    await delay(80);
    const u = requireUser();
    if (u instanceof Response) return u;
    const q = (new URL(request.url).searchParams.get('q') ?? '').trim().toLowerCase();
    const results: SearchResult[] = [];
    if (!q) return HttpResponse.json({ results });
    const has = (name: string) => name.toLowerCase().includes(q);
    const take = (list: SearchResult[]) => results.push(...list.slice(0, 8));
    const projectName = (id: string) => db.projects.find((p) => p.id === id)?.name ?? '';
    const listed = (project: string) => keyAccess(u, project) !== 'none';
    take(
      db.projects
        .filter((p) => (has(p.name) || has(p.displayName)) && canSeeProject(u, p.name))
        .map((p) => ({
          kind: 'project',
          name: p.name,
          project: '',
          display_name: p.displayName || undefined,
        })),
    );
    take(
      db.envs
        .filter((e) => has(e.name) && canSeeProject(u, projectName(e.projectId)))
        .map((e) => ({
          kind: 'environment',
          name: e.name,
          project: projectName(e.projectId),
          environment: e.name,
        })),
    );
    take(
      db.envs.flatMap((e) =>
        [...e.folders]
          .filter(
            (f) => f !== '/' && has(f.slice(f.lastIndexOf('/') + 1)) && listed(projectName(e.projectId)),
          )
          .map((f) => ({
            kind: 'folder' as const,
            name: f.slice(f.lastIndexOf('/') + 1),
            project: projectName(e.projectId),
            environment: e.name,
            folder: f,
          })),
      ),
    );
    take(
      db.keys
        .filter((k) => !k.deleted && has(k.key))
        .map((k) => ({ k, ...locate(k) }))
        .filter((x) => listed(x.p?.name ?? ''))
        .map(({ k, p, e }) => ({
          kind: 'secret' as const,
          name: k.key,
          project: p?.name ?? '',
          environment: e?.name ?? '',
          folder: k.folder,
          id: k.id,
        })),
    );
    take(
      certsState()
        .certs.filter((c) => has(c.name) && (u.role !== 'member' || listed(c.project)))
        .map((c) => ({ kind: 'certificate', name: c.name, project: c.project, id: c.id })),
    );
    take(
      kmsKeys()
        .filter((k) => has(k.name) && (u.role !== 'member' || listed(k.project)))
        .map((k) => ({ kind: 'kms_key', name: k.name, project: k.project })),
    );
    return HttpResponse.json({ results });
  }),
  http.post(`${API}/orgs/:org/secrets/:secret/share`, async ({ params }) => {
    await delay(120);
    const u = requireUser();
    if (u instanceof Response) return u;
    const k = db.keys.find((x) => x.id === params.secret && !x.deleted);
    if (!k) return problem(404, 'not_found');
    const { p, e } = locate(k);
    if (keyAccess(u, p?.name ?? '') === 'none') return problem(403, 'forbidden');
    const token = crypto.randomUUID().replaceAll('-', '');
    const expires = new Date(Date.now() + 24 * 3600_000).toISOString();
    shareLinks.set(token, { keyId: k.id, version: k.version, by: u.username, expires });
    audit(
      u.username,
      'secret.share',
      'secret',
      `${p?.name}/${e?.name}:${k.folder === '/' ? '' : k.folder}/${k.key}`,
      {
        version: k.version,
      },
    );
    return HttpResponse.json({ token, expires_at: expires }, { status: 201 });
  }),
  http.post(`${API}/shares/:token`, async ({ params }) => {
    await delay(120);
    const link = shareLinks.get(String(params.token));
    shareLinks.delete(String(params.token));
    const k = link && db.keys.find((x) => x.id === link.keyId && !x.deleted);
    const v = k?.versions.find((x) => x.version === link?.version);
    if (!link || !k || !v || Date.parse(link.expires) < Date.now()) return problem(404, 'not_found');
    const type = v.valueType;
    return HttpResponse.json({
      key: k.key,
      value_type: type,
      value: type === 'file' ? undefined : v.value,
      file: type === 'file' ? v.value : undefined,
      file_name: v.fileName ?? undefined,
      shared_by: link.by,
      expires_at: link.expires,
    });
  }),
  http.post(`${API}/orgs/:org/secrets/:secret/rollback`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const k = db.keys.find((x) => x.id === params.secret);
    if (!k) return problem(404, 'not_found');
    const body = (await request.json()) as RollbackSecretInputBody;
    if (k.version !== body.expected_version) return problem(409, 'stale');
    const target = k.versions.find((v) => v.version === body.version);
    if (!target || target.op === 'delete')
      return problem(422, 'validation_failed', [{ location: 'body.version', code: 'invalid_version' }]);
    const { e, p } = locate(k);
    if (e?.protected && p)
      return holdRollback(u, p.name, e, { key: k, version: body.version, note: body.note }, {});
    const now = new Date().toISOString();
    const cs: MChangeset = {
      id: newId(),
      envId: k.envId,
      kind: 'secret_rollback',
      at: now,
      by: u.username,
      rollbackTo: null,
      items: [],
    };
    db.changesets.push(cs);
    restore(k, target, u.username, now, cs);
    return HttpResponse.json({ version: k.version });
  }),
];

const BUILTIN_FILE_DEFAULT = 1 << 20;
const BUILTIN_FILE_MAX = 100 << 20;
const BUILTIN_REMINDERS = [30, 14, 7, 1];
const fileMax = () => db.limits.fileMax ?? BUILTIN_FILE_MAX;
const fileDefault = () => Math.min(db.limits.fileDefault ?? BUILTIN_FILE_DEFAULT, fileMax());
const defaultReminders = () => db.limits.reminders ?? BUILTIN_REMINDERS;

/** The file size limit of the organization, held to the instance maximum. */
function orgFileLimit(): { value: number; limited: boolean } {
  const own = db.org.fileSizeLimit;
  if (own === null) return { value: fileDefault(), limited: false };
  return own > fileMax() ? { value: fileMax(), limited: true } : { value: own, limited: false };
}

function limitsVersion(): string {
  return versionOf(db.limits);
}

/** Like the server, one version covers every organization setting. */
function orgSettingsVersion(): string {
  return versionOf(db.org.fileSizeLimit, db.org.expiryReminders, webhookSetting(true).value);
}

function limitsBody(): InstanceLimitsOutputBody {
  return {
    version: limitsVersion(),
    file_size_default: { value: fileDefault(), default: BUILTIN_FILE_DEFAULT, editable: true },
    file_size_max: { value: fileMax(), default: BUILTIN_FILE_MAX, editable: true },
    expiry_reminders: { value: defaultReminders(), default: BUILTIN_REMINDERS, editable: true },
  };
}

function settingsBody(u: MUser): OrgSettingsOutputBody {
  const perms = permissions(u);
  const file = orgFileLimit();
  return {
    version: orgSettingsVersion(),
    file_size_limit: perms['secrets.file_size_limit']
      ? {
          value: file.value,
          default: fileDefault(),
          editable: perms['secrets.file_size_limit'] === 'edit',
          max: fileMax(),
          limited: file.limited || undefined,
        }
      : undefined,
    expiry_reminders: perms['certificates.expiry_reminders']
      ? {
          value: db.org.expiryReminders ?? defaultReminders(),
          default: defaultReminders(),
          editable: perms['certificates.expiry_reminders'] === 'edit',
        }
      : undefined,
    expiry_webhooks: perms['certificates.expiry_reminders']
      ? webhookSetting(perms['certificates.expiry_reminders'] === 'edit')
      : undefined,
  };
}

type MAuditEvent = MockDB['audit'][number];

/**
 * Actions the server records without an organization, in the order 实例审计
 * offers them. They show in 实例审计 and not in the organization's log; a
 * restore shows in both.
 */
const INSTANCE_ACTIONS = [
  'backup.snapshot',
  'instance.restore',
  'backup.target_create',
  'backup.target_update',
  'backup.target_delete',
  'backup.key_set',
  'backup.key_clear',
  'backup.retention_update',
  'mail.update',
  'instance.unseal',
  'instance.custody',
  'instance.root_key_rotate',
  'instance.limits_update',
  'instance.registration_update',
  'instance.mcp_update',
  'github.app_create',
  'github.app_delete',
  'instance.login_update',
  'user.register',
  'idp.create',
  'idp.update',
  'idp.delete',
  'auth.login',
  'auth.login_failed',
  'auth.logout',
  'passkey.create',
  'passkey.delete',
  'cli.login',
  'cli.login_denied',
  'cli.logout',
  'cli.revoke',
  'machine.login_failed',
];

/**
 * Of those, the ones that go to the user's organizations when there are any:
 * logins and Passkeys of the account. Every mock user belongs to the
 * organization, so the mock keeps them there (a failed login with an unknown
 * username too, which the server records for the instance).
 */
const ORG_WHEN_MEMBER = [
  'auth.login',
  'auth.login_failed',
  'auth.logout',
  'passkey.create',
  'passkey.delete',
  'cli.login',
  'cli.login_denied',
  'cli.logout',
  'cli.revoke',
  'machine.login_failed',
];

function inInstanceLog(a: MAuditEvent) {
  return INSTANCE_ACTIONS.includes(a.action) && !ORG_WHEN_MEMBER.includes(a.action);
}

function inOrgLog(a: MAuditEvent) {
  return a.action === 'instance.restore' || !inInstanceLog(a);
}

function auditPage(q: URLSearchParams, events: MAuditEvent[], actions: string[]) {
  const limit = Number(q.get('limit') ?? 50);
  const offset = Number(q.get('cursor') ?? 0);
  const rows = filterAudit(q, events);
  const page = rows.slice(offset, offset + limit);
  return HttpResponse.json({
    events: page.map(eventView),
    next_cursor: offset + limit < rows.length ? String(offset + limit) : null,
    actions,
  });
}

function auditExport(q: URLSearchParams, events: MAuditEvent[], fileName: string) {
  const csv = [
    'time,actor,action,resource,result',
    ...filterAudit(q, events).map((r) => [r.at, r.actor, r.action, r.resource, r.result].join(',')),
  ].join('\n');
  return new HttpResponse(`﻿${csv}`, {
    headers: {
      'Content-Type': 'text/csv; charset=utf-8',
      'Content-Disposition': `attachment; filename="${fileName}"`,
    },
  });
}

function filterAudit(q: URLSearchParams, events: MAuditEvent[]) {
  const actor = q.get('actor')?.toLowerCase();
  const resource = q.get('resource')?.toLowerCase();
  const action = q.get('action');
  const from = q.get('from') ?? new Date(Date.now() - 7 * 86_400_000).toISOString();
  const to = q.get('to');
  return events.filter(
    (a) =>
      (!actor || a.actor.toLowerCase().includes(actor)) &&
      (!resource || a.resource.toLowerCase().includes(resource)) &&
      (!action || a.action === action) &&
      a.at >= from &&
      (!to || a.at < to),
  );
}

function eventView(a: MockDB['audit'][number]): EventView {
  return {
    id: a.id,
    at: a.at,
    actor_type: a.actorType,
    actor: a.actor,
    action: a.action,
    resource_type: a.resourceType,
    resource: a.resource,
    result: a.result,
    ip: a.ip,
    detail: a.detail,
  };
}

function restore(k: MKey, v: MKey['versions'][number], by: string, at: string, cs: MChangeset) {
  updateKey(
    db,
    k,
    {
      key: v.key,
      value: v.value,
      valueType: v.valueType,
      fileName: v.fileName,
      refId: v.refId,
      refLabel: v.refLabel,
      deleted: false,
    },
    by,
    at,
    'rollback',
    cs,
  );
}

function planRollback(e: MEnv, at: string) {
  const steps: { key: MKey; target?: MKey['versions'][number]; change: RollbackChange }[] = [];
  for (const k of db.keys.filter((x) => x.envId === e.id)) {
    const then = [...k.versions].reverse().find((v) => v.at <= at);
    const wantLive = then && then.op !== 'delete';
    const base = { secret_id: k.id, folder: k.folder, key: then?.key ?? k.key };
    if (!wantLive && !k.deleted) steps.push({ key: k, change: { ...base, change: 'delete' } });
    else if (wantLive && k.deleted)
      steps.push({ key: k, target: then, change: { ...base, change: 'restore' } });
    else if (wantLive && then && k.version !== then.version)
      steps.push({ key: k, target: then, change: { ...base, change: 'update' } });
  }
  return steps;
}

export function applyChanges(u: MUser, projectName: string, e: MEnv, body: ApplyChangesInputBody) {
  const errors: FieldError[] = [];
  let conflict = false;
  const plan: (() => void)[] = [];
  const now = new Date().toISOString();
  const cs: MChangeset = {
    id: newId(),
    envId: e.id,
    kind: 'edit',
    at: now,
    by: u.username,
    rollbackTo: null,
    items: [],
  };
  const live = liveKeys(e.id);
  const touched = new Set<string>();
  const finalNames = new Map<string, number>();
  const limit = orgFileLimit().value;

  const resolveRef = (c: ApplyChangesInputBody['changes'][number]) => {
    let src: MKey | undefined;
    if (c.ref_secret_id) src = db.keys.find((k) => k.id === c.ref_secret_id && !k.deleted);
    else {
      const m = refPattern.exec(c.value ?? '');
      // The server explains which part of the reference is missing.
      if (!findProject(m?.[1] ?? ''))
        return { code: 'ref_invalid', message: 'source project not found' } as const;
      const found = m && findEnv(m[1] ?? '', m[2] ?? '');
      if (!found) return { code: 'ref_invalid', message: 'source environment not found' } as const;
      const matches = liveKeys(found.e.id).filter((k) => k.key === m?.[3]);
      if (matches.length > 1) return { code: 'ref_ambiguous' } as const;
      src = matches[0];
    }
    if (!src) return { code: 'ref_invalid', message: 'source key not found' } as const;
    if (src.refId || src.refLabel) return { code: 'ref_is_reference' } as const;
    return { src } as const;
  };

  const readValue = (i: number, c: ApplyChangesInputBody['changes'][number]) => {
    if (c.ref_secret_id || (c.value_type === 'text' && refPattern.test(c.value ?? ''))) {
      const r = resolveRef(c);
      if ('code' in r) {
        errors.push({
          location: `body.changes[${i}].value`,
          code: r.code ?? 'ref_invalid',
          ...('message' in r ? { message: r.message } : {}),
        });
        return null;
      }
      return {
        valueType: 'text' as const,
        value: '',
        fileName: null,
        refId: r.src.id,
        refLabel: labelOf(db, r.src),
      };
    }
    if (c.value_type === 'file') {
      if (((c.file?.length ?? 0) * 3) / 4 > limit) {
        errors.push({ location: `body.changes[${i}].file`, code: 'file_too_large' });
        return null;
      }
      return {
        valueType: 'file' as const,
        value: c.file ?? '',
        fileName: c.file_name ?? 'file',
        refId: null,
        refLabel: null,
      };
    }
    if (c.value_type === 'text' && /[\r\n]/.test(c.value ?? '')) {
      errors.push({ location: `body.changes[${i}].value`, code: 'invalid_value' });
      return null;
    }
    return {
      valueType: c.value_type ?? 'text',
      value: c.value ?? '',
      fileName: null,
      refId: null,
      refLabel: null,
    };
  };

  body.changes.forEach((c, i) => {
    if (c.op === 'create') {
      if (!c.key || !keyPattern.test(c.key)) {
        errors.push({ location: `body.changes[${i}].key`, code: 'invalid_key' });
        return;
      }
      if (!e.folders.has(c.folder ?? '')) {
        errors.push({ location: `body.changes[${i}].folder`, code: 'folder_not_found' });
        return;
      }
      const v = readValue(i, c);
      if (!v) return;
      const name = `${c.folder}\u0000${c.key}`;
      finalNames.set(name, (finalNames.get(name) ?? 0) + 1);
      plan.push(() => {
        const k: MKey = {
          id: newId(),
          envId: e.id,
          folder: c.folder ?? '/',
          key: c.key ?? '',
          version: 0,
          ...v,
          deleted: false,
          updatedAt: now,
          updatedBy: u.username,
          versions: [],
        };
        db.keys.push(k);
        // Version 1 is written by updateKey with op create.
        updateKey(db, k, {}, u.username, now, 'create', cs);
      });
      return;
    }
    const k = live.find((x) => x.id === c.secret_id);
    if (k && rotatedKeyIds().has(k.id)) {
      errors.push({ location: `body.changes[${i}].secret_id`, code: 'secret_rotated' });
      return;
    }
    if (!k || k.version !== c.expected_version) {
      errors.push({ location: `body.changes[${i}].expected_version`, code: 'stale' });
      conflict = true;
      return;
    }
    touched.add(k.id);
    if (c.op === 'delete') {
      plan.push(() => updateKey(db, k, { deleted: true }, u.username, now, 'delete', cs));
      return;
    }
    const key = c.key || k.key;
    if (!keyPattern.test(key)) {
      errors.push({ location: `body.changes[${i}].key`, code: 'invalid_key' });
      return;
    }
    const name = `${k.folder}\u0000${key}`;
    finalNames.set(name, (finalNames.get(name) ?? 0) + 1);
    if (c.localize) {
      const src = db.keys.find((x) => x.id === k.refId);
      if (!src || src.deleted) {
        errors.push({ location: `body.changes[${i}].localize`, code: 'ref_invalid' });
        return;
      }
      plan.push(() =>
        updateKey(
          db,
          k,
          {
            key,
            value: src.value,
            valueType: src.valueType,
            fileName: src.fileName,
            refId: null,
            refLabel: null,
          },
          u.username,
          now,
          'update',
          cs,
        ),
      );
      return;
    }
    if (!c.value_type) {
      plan.push(() => updateKey(db, k, { key }, u.username, now, 'update', cs));
      return;
    }
    const v = readValue(i, c);
    if (!v) return;
    plan.push(() => updateKey(db, k, { key, ...v }, u.username, now, 'update', cs));
  });

  for (const k of live) {
    if (touched.has(k.id)) continue;
    const name = `${k.folder}\u0000${k.key}`;
    finalNames.set(name, (finalNames.get(name) ?? 0) + 1);
  }
  body.changes.forEach((c, i) => {
    const folder = c.op === 'create' ? c.folder : live.find((x) => x.id === c.secret_id)?.folder;
    const key = c.key || live.find((x) => x.id === c.secret_id)?.key;
    if (c.op !== 'delete' && (finalNames.get(`${folder}\u0000${key}`) ?? 0) > 1) {
      errors.push({ location: `body.changes[${i}].key`, code: 'key_exists' });
      conflict = true;
    }
  });

  if (errors.length)
    return problem(conflict ? 409 : 422, conflict ? 'conflict' : 'validation_failed', errors);
  db.changesets.push(cs);
  for (const run of plan) run();
  for (const item of cs.items) {
    audit(
      u.username,
      `secret.${item.op}`,
      'secret',
      `${projectName}/${e.name}:${item.folder === '/' ? '' : item.folder}/${item.key}`,
      {
        version: item.version,
      },
    );
  }
  return HttpResponse.json({ changeset_id: cs.id, changed: cs.items.length });
}
