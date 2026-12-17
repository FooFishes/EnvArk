/**
 * Mock API of 机器身份: AppRoles and OIDC federation trust rules. Follows the
 * server's rules (internal/machine): names are unique across both kinds and
 * use lowercase letters, digits and hyphens; the Secret comes back only when
 * it is generated; deleting an identity deletes its path policies.
 */
import { HttpResponse, http } from 'msw';
import type {
  AppRole,
  FieldError,
  MachinePolicy,
  NewAppRole,
  Problem,
  TrustRule,
  TrustRuleSettings,
  UpdateAppRoleInputBody,
  UpdateTrustRuleInputBody,
} from '@/api/gen/types.gen';
import { normalizeCidr } from '@/features/members/machines/ip';
import { normalizeIssuer, validBranch, validRepository } from '@/features/members/machines/rules';
import { type MUser, newId } from './db';
import { db } from './handlers';
import { account, can, st } from './membersDb';
import { staleAnswer, versionOf } from './version';

const GITHUB_ISSUER = 'https://token.actions.githubusercontent.com';
const API = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const MAX_ALLOWLIST = 50;
const MAX_RENEWALS = 100_000;

interface MAppRole {
  kind: 'approle';
  id: string;
  name: string;
  clientId: string;
  secret: string;
  ipAllowlist: string[];
  expiresAt: string;
  maxRenewals: number;
  renewals: number;
  secretCreatedAt: string;
  lastAuthAt: string | null;
  createdAt: string;
}

interface MTrustRule {
  kind: 'oidc';
  id: string;
  name: string;
  issuer: string;
  audience: string;
  repository: string;
  branches: string[];
  environment: string;
  lastAuthAt: string | null;
  createdAt: string;
}

type MMachine = MAppRole | MTrustRule;

const DAY = 86_400_000;
const at = (days: number, hours = 0) => new Date(Date.now() + days * DAY + hours * 3_600_000).toISOString();

let seq = 0;
function machineId(): string {
  seq++;
  return `30000000-0000-4000-8000-${seq.toString(16).padStart(12, '0')}`;
}

const BASE62 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';
function random(n: number, alphabet = BASE62): string {
  const bytes = crypto.getRandomValues(new Uint8Array(n));
  return Array.from(bytes, (b) => alphabet[b % alphabet.length]).join('');
}
const newClientId = () => `ar_${random(8)}`;
const newSecret = () => `ars_${random(43, `${BASE62}-_`)}`;

function seed(): MMachine[] {
  const role = (
    name: string,
    clientId: string,
    ipAllowlist: string[],
    expiresIn: number,
    maxRenewals: number,
    renewals: number,
    lastAuthHours: number | null,
  ): MAppRole => ({
    kind: 'approle',
    id: machineId(),
    name,
    clientId,
    secret: newSecret(),
    ipAllowlist,
    expiresAt: at(expiresIn),
    maxRenewals,
    renewals,
    secretCreatedAt: at(-90),
    lastAuthAt: lastAuthHours === null ? null : at(0, -lastAuthHours),
    createdAt: at(-90),
  });
  const rule = (
    name: string,
    repository: string,
    branches: string[],
    environment: string,
    lastAuthHours: number | null,
  ): MTrustRule => ({
    kind: 'oidc',
    id: machineId(),
    name,
    issuer: GITHUB_ISSUER,
    audience: 'envark',
    repository,
    branches,
    environment,
    lastAuthAt: lastAuthHours === null ? null : at(0, -lastAuthHours),
    createdAt: at(-60),
  });
  return [
    role('jenkins-deploy', 'ar_7Kq2Wm9x', ['10.0.8.0/24'], 182, 12, 3, 2),
    role('envarkd-prod-01', 'ar_Pz4nC8tL', ['172.16.4.21/32'], 9, 24, 20, 0.2),
    role('envarkd-staging', 'ar_Hd6yR1vQ', ['172.16.5.0/24', '172.16.6.0/24'], 120, 12, 12, 30),
    role('legacy-cron', 'ar_Xb3mT5eJ', ['10.0.3.7/32'], -5, 12, 4, 24 * 20),
    rule('gha-payment-api', 'acme/payment-api', ['main'], 'production', 5),
    rule('gha-web-app', 'acme/web-app', ['main', 'release/*'], '', 26),
    rule('gha-mobile-app', 'acme/mobile-app', ['release/*'], 'production', null),
  ];
}

let state: MMachine[] | null = null;
const machines = () => {
  state ??= seed();
  return state;
};

/** Starts over from the seed; call next to the other mock resets. */
export function resetMachines() {
  state = null;
  seq = 0;
}

/** The id of a machine identity by name, for tests. */
export function machineIdOf(name: string): string {
  const m = machines().find((x) => x.name === name);
  if (!m) throw new Error(`no machine identity ${name}`);
  return m.id;
}

/** A machine identity of the organization, for path policies. */
export function machineById(id: string): { name: string; kind: 'approle' | 'oidc' } | undefined {
  const m = machines().find((x) => x.id === id);
  return m && { name: m.name, kind: m.kind };
}

// Answers ---------------------------------------------------------------------

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}
const invalid = (fields: FieldError[]) => problem(422, 'validation_failed', fields);
const field = (location: string, code: string): FieldError => ({ location, code });
const nameTaken = () => problem(409, 'name_taken', [field('body.name', 'name_taken')]);

/** The caller when they hold the level on 机器身份, else an error answer. */
function allow(org: unknown, want: 'view' | 'edit'): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw || raw.startsWith('pending:')) return problem(401, 'unauthenticated');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return can(u, 'members.machine', want) ? u : problem(403, 'forbidden');
}

function record(actor: string, action: string, resource: string, detail: Record<string, unknown>) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: 'user',
    actor,
    action,
    resourceType: 'machine',
    resource,
    result: 'success',
    ip: '127.0.0.1',
    detail,
  });
}

// Views -----------------------------------------------------------------------

const policiesOf = (id: string) =>
  st().policies.filter((p) => p.subjectType === 'machine' && p.subjectId === id);

function status(r: MAppRole): AppRole['status'] {
  if (Date.parse(r.expiresAt) <= Date.now()) return 'expired';
  return r.renewals >= r.maxRenewals ? 'exhausted' : 'active';
}

function appRoleView(r: MAppRole): AppRole {
  return {
    id: r.id,
    name: r.name,
    client_id: r.clientId,
    ip_allowlist: r.ipAllowlist,
    expires_at: r.expiresAt,
    max_renewals: r.maxRenewals,
    renewals: r.renewals,
    status: status(r),
    secret_created_at: r.secretCreatedAt,
    ...(r.lastAuthAt ? { last_auth_at: r.lastAuthAt } : {}),
    policy_count: policiesOf(r.id).length,
    created_at: r.createdAt,
    version: appRoleVersion(r),
  };
}

const appRoleVersion = (r: MAppRole) => versionOf(r.name, r.ipAllowlist, r.expiresAt, r.maxRenewals);
const trustRuleVersion = (r: MTrustRule) =>
  versionOf(r.name, r.issuer, r.audience, r.repository, r.branches, r.environment);

function trustRuleView(r: MTrustRule): TrustRule {
  return {
    id: r.id,
    name: r.name,
    provider: r.issuer === GITHUB_ISSUER ? 'github' : 'custom',
    issuer: r.issuer,
    audience: r.audience,
    repository: r.repository,
    branches: r.branches,
    environment: r.environment,
    ...(r.lastAuthAt ? { last_auth_at: r.lastAuthAt } : {}),
    policy_count: policiesOf(r.id).length,
    created_at: r.createdAt,
    version: trustRuleVersion(r),
  };
}

function policyViews(id: string): MachinePolicy[] {
  return policiesOf(id).map((p) => ({
    id: p.id,
    project: { id: db.projects.find((x) => x.name === p.project)?.id ?? '', name: p.project },
    scope: p.scope,
    actions: p.actions,
    created_at: p.createdAt,
  }));
}

// Rules -----------------------------------------------------------------------

const NAME = /^[a-z0-9][a-z0-9-]{0,62}$/;

function nameProblems(name: string, self?: string): FieldError[] | 'taken' {
  if (!NAME.test(name)) return [field('body.name', 'invalid_name')];
  const taken = machines().some((m) => m.id !== self && m.name.toLowerCase() === name.toLowerCase());
  return taken ? 'taken' : [];
}

function allowlistProblems(entries: string[]): { list: string[]; fields: FieldError[] } {
  const fields: FieldError[] = [];
  const list: string[] = [];
  entries.forEach((e, i) => {
    const c = normalizeCidr(e);
    if (!c) fields.push(field(`body.ip_allowlist[${i}]`, 'invalid_cidr'));
    else if (!list.includes(c)) list.push(c);
  });
  if (entries.length === 0) fields.push(field('body.ip_allowlist', 'ip_allowlist_empty'));
  if (list.length > MAX_ALLOWLIST) fields.push(field('body.ip_allowlist', 'ip_allowlist_too_long'));
  return { list, fields };
}

/** The fields of an AppRole, defaults filled in. */
type AppRoleFields = Required<NewAppRole>;

function appRoleProblems(b: AppRoleFields, self?: string, keepExpiry?: string) {
  const name = (b.name ?? '').trim();
  const naming = nameProblems(name, self);
  const fields = naming === 'taken' ? [] : [...naming];
  const allow = allowlistProblems(b.ip_allowlist ?? []);
  fields.push(...allow.fields);
  const unchanged = keepExpiry !== undefined && b.expires_at === keepExpiry;
  if (!unchanged && !(Date.parse(b.expires_at) > Date.now()))
    fields.push(field('body.expires_at', 'expiry_in_past'));
  if (!Number.isInteger(b.max_renewals) || b.max_renewals < 1 || b.max_renewals > MAX_RENEWALS)
    fields.push(field('body.max_renewals', 'invalid_max_renewals'));
  return { name, list: allow.list, fields, taken: naming === 'taken' };
}

function ruleProblems(b: TrustRuleSettings, self?: string) {
  const name = (b.name ?? '').trim();
  const naming = nameProblems(name, self);
  const fields = naming === 'taken' ? [] : [...naming];
  const issuer = normalizeIssuer(b.issuer ?? '');
  if (!issuer) fields.push(field('body.issuer', 'invalid_issuer'));
  const audience = (b.audience ?? '').trim();
  if (!audience || /\s/.test(audience)) fields.push(field('body.audience', 'invalid_audience'));
  const repository = (b.repository ?? '').trim();
  if (!validRepository(repository)) fields.push(field('body.repository', 'invalid_repository'));
  const branches: string[] = [];
  (b.branches ?? []).forEach((raw, i) => {
    const x = raw.trim();
    if (!validBranch(x)) fields.push(field(`body.branches[${i}]`, 'invalid_branch'));
    else if (!branches.includes(x)) branches.push(x);
  });
  if (!b.branches?.length) fields.push(field('body.branches', 'branches_empty'));
  if (branches.length > 20) fields.push(field('body.branches', 'invalid_branch'));
  const environment = (b.environment ?? '').trim();
  // biome-ignore lint/suspicious/noControlCharactersInRegex: the server refuses control characters
  if (/[\u0000-\u001f\u007f]/.test(environment))
    fields.push(field('body.environment', 'invalid_environment'));
  return {
    rule: { name, issuer: issuer ?? '', audience, repository, branches, environment },
    fields,
    taken: naming === 'taken',
  };
}

const ruleDetail = (r: MTrustRule) => ({
  kind: 'oidc',
  issuer: r.issuer,
  audience: r.audience,
  repository: r.repository,
  branches: r.branches,
  environment: r.environment,
});

function remove(id: string) {
  const s = st();
  const removed = s.policies.filter((p) => p.subjectType === 'machine' && p.subjectId === id).length;
  s.policies = s.policies.filter((p) => !(p.subjectType === 'machine' && p.subjectId === id));
  state = machines().filter((m) => m.id !== id);
  return removed;
}

const findRole = (id: unknown) => machines().find((m): m is MAppRole => m.kind === 'approle' && m.id === id);
const findRule = (id: unknown) => machines().find((m): m is MTrustRule => m.kind === 'oidc' && m.id === id);

// Handlers --------------------------------------------------------------------

export const machineHandlers = [
  http.get(`${API}/machines`, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const all = machines();
    return HttpResponse.json({
      approles: all.filter((m): m is MAppRole => m.kind === 'approle').map(appRoleView),
      trust_rules: all.filter((m): m is MTrustRule => m.kind === 'oidc').map(trustRuleView),
    });
  }),

  http.post(`${API}/approles`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const raw = (await request.json()) as NewAppRole;
    // Like the server: six months and 12 renewals when left out.
    const sixMonths = new Date();
    sixMonths.setMonth(sixMonths.getMonth() + 6);
    const body: AppRoleFields = {
      ...raw,
      expires_at: raw.expires_at ?? sixMonths.toISOString(),
      max_renewals: raw.max_renewals ?? 12,
    };
    const p = appRoleProblems(body);
    if (p.fields.length) return invalid(p.fields);
    if (p.taken) return nameTaken();
    const now = new Date().toISOString();
    const r: MAppRole = {
      kind: 'approle',
      id: machineId(),
      name: p.name,
      clientId: newClientId(),
      secret: newSecret(),
      ipAllowlist: p.list,
      expiresAt: new Date(body.expires_at).toISOString(),
      maxRenewals: body.max_renewals,
      renewals: 0,
      secretCreatedAt: now,
      lastAuthAt: null,
      createdAt: now,
    };
    machines().push(r);
    record(u.username, 'machine.create', r.name, {
      kind: 'approle',
      ip_allowlist: r.ipAllowlist,
      expires_at: r.expiresAt,
      max_renewals: r.maxRenewals,
    });
    return HttpResponse.json({ approle: appRoleView(r), secret: r.secret }, { status: 201 });
  }),

  http.get(`${API}/approles/:approle`, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const r = findRole(params.approle);
    if (!r) return problem(404, 'not_found');
    return HttpResponse.json({ approle: appRoleView(r), policies: policyViews(r.id) });
  }),

  http.patch(`${API}/approles/:approle`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const r = findRole(params.approle);
    if (!r) return problem(404, 'not_found');
    const body = (await request.json()) as UpdateAppRoleInputBody;
    const refused = staleAnswer(body.version, appRoleVersion(r));
    if (refused) return refused;
    const next: AppRoleFields = {
      name: body.name ?? r.name,
      ip_allowlist: body.ip_allowlist ?? r.ipAllowlist,
      expires_at: body.expires_at ?? r.expiresAt,
      max_renewals: body.max_renewals ?? r.maxRenewals,
    };
    const p = appRoleProblems(next, r.id, r.expiresAt);
    if (p.fields.length) return invalid(p.fields);
    if (p.taken) return nameTaken();
    const changed: string[] = [];
    if (p.name !== r.name) changed.push('name');
    if (p.list.join() !== r.ipAllowlist.join()) changed.push('ip_allowlist');
    const expiresAt = new Date(next.expires_at).toISOString();
    if (expiresAt !== r.expiresAt) changed.push('expires_at');
    if (next.max_renewals !== r.maxRenewals) changed.push('max_renewals');
    if (changed.length) {
      const before = r.name;
      Object.assign(r, { name: p.name, ipAllowlist: p.list, expiresAt, maxRenewals: next.max_renewals });
      record(u.username, 'machine.update', r.name, {
        kind: 'approle',
        fields: changed,
        ...(before !== r.name ? { previous_name: before } : {}),
      });
    }
    return HttpResponse.json(appRoleView(r));
  }),

  http.delete(`${API}/approles/:approle`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const r = findRole(params.approle);
    if (!r) return problem(404, 'not_found');
    const policies = remove(r.id);
    record(u.username, 'machine.delete', r.name, { kind: 'approle', policies });
    return new HttpResponse(null, { status: 204 });
  }),

  http.post(`${API}/approles/:approle/secret`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const r = findRole(params.approle);
    if (!r) return problem(404, 'not_found');
    Object.assign(r, { secret: newSecret(), secretCreatedAt: new Date().toISOString(), renewals: 0 });
    record(u.username, 'machine.secret_regenerate', r.name, { kind: 'approle' });
    return HttpResponse.json({ approle: appRoleView(r), secret: r.secret });
  }),

  http.post(`${API}/trust-rules`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const p = ruleProblems((await request.json()) as TrustRuleSettings);
    if (p.fields.length) return invalid(p.fields);
    if (p.taken) return nameTaken();
    const r: MTrustRule = {
      kind: 'oidc',
      id: machineId(),
      ...p.rule,
      lastAuthAt: null,
      createdAt: new Date().toISOString(),
    };
    machines().push(r);
    record(u.username, 'machine.create', r.name, ruleDetail(r));
    return HttpResponse.json(trustRuleView(r), { status: 201 });
  }),

  http.get(`${API}/trust-rules/:rule`, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const r = findRule(params.rule);
    if (!r) return problem(404, 'not_found');
    return HttpResponse.json({ trust_rule: trustRuleView(r), policies: policyViews(r.id) });
  }),

  http.patch(`${API}/trust-rules/:rule`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const r = findRule(params.rule);
    if (!r) return problem(404, 'not_found');
    const body = (await request.json()) as UpdateTrustRuleInputBody;
    const refused = staleAnswer(body.version, trustRuleVersion(r));
    if (refused) return refused;
    const p = ruleProblems(
      {
        name: body.name ?? r.name,
        issuer: body.issuer ?? r.issuer,
        audience: body.audience ?? r.audience,
        repository: body.repository ?? r.repository,
        branches: body.branches ?? r.branches,
        environment: body.environment ?? r.environment,
      },
      r.id,
    );
    if (p.fields.length) return invalid(p.fields);
    if (p.taken) return nameTaken();
    const before = r.name;
    Object.assign(r, p.rule);
    record(u.username, 'machine.update', r.name, {
      ...ruleDetail(r),
      ...(before !== r.name ? { previous_name: before } : {}),
    });
    return HttpResponse.json(trustRuleView(r));
  }),

  http.delete(`${API}/trust-rules/:rule`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const r = findRule(params.rule);
    if (!r) return problem(404, 'not_found');
    const policies = remove(r.id);
    record(u.username, 'machine.delete', r.name, { kind: 'oidc', policies });
    return new HttpResponse(null, { status: 204 });
  }),
];
