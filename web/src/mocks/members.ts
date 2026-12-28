/**
 * Mock API of 成员与权限: users, user groups, roles with their grants, and
 * path policies. Follows the server's rules (internal/members): the
 * organization keeps an enabled administrator, users cannot disable
 * themselves, names are unique, scopes are checked.
 */
import { HttpResponse, http } from 'msw';
import type {
  BuiltinRole,
  ChangeLoginMethodInputBody,
  CreateGroupInputBody,
  CreateInvitationInputBody,
  CreateMemberInputBody,
  CreatePolicyInputBody,
  CustomRole,
  FieldError,
  Grant,
  GrantRoleInputBody,
  GroupDetailOutputBody,
  GroupMemberInputBody,
  GroupSummary,
  Invitation,
  InvitationOutputBody,
  InvitationsOutputBody,
  MemberDetailOutputBody,
  MemberSummary,
  Policy,
  PolicyGrant,
  Problem,
  RoleBody,
  ScopePreviewOutputBody,
  Subject,
  UpdateGroupInputBody,
  UpdateRoleInputBody,
} from '@/api/gen/types.gen';
import {
  parseResourceScope,
  parseScope,
  resourceKind,
  scopeMatches,
  scopeString,
} from '@/features/members/scope';
import { isEmail } from '@/lib/email';
import { templateExists } from './ca';
import { certExists, certsState } from './certsDb';
import { projectDatabases } from './databases';
import { type MUser, newId } from './db';
import { db, requireRecentAuth } from './handlers';
import { kmsKeyExists } from './kms';
import { machineById } from './machines';
import {
  account,
  activeAdmins,
  type BuiltinGrant,
  bindingsOf,
  can,
  GROUP_ITEMS,
  groupsOf,
  holdsBuiltin,
  type MBinding,
  type MGroup,
  type MInvitation,
  type MPolicy,
  type MRole,
  memberId,
  ORG_GROUPS,
  resetMembers,
  restore,
  settingsOf,
  snapshot,
  st,
  syncRoles,
  userById,
  userByName,
} from './membersDb';
import { isShared, OUTSIDERS } from './orgs';
import { clearLoginIdp, idpById, loginIdp, loginMethod, mfaMethods, setLoginIdp, ssoState } from './sso';
import { staleAnswer, versionOf } from './version';

export { resetMembers };

const API = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const BUILTIN_ORDER = ['instance_admin', 'org_admin', 'member', 'auditor'];
const ACTIONS = ['list', 'read', 'write', 'delete', 'rollback'];
const RESOURCE_ACTIONS = {
  kms: ['sign', 'crypt', 'manage'],
  cert: ['view', 'private_key', 'manage'],
  tpl: ['issue'],
  db: ['creds', 'manage'],
};

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const invalid = (fields: FieldError[]) => problem(422, 'validation_failed', fields);
const field = (location: string, code: string): FieldError => ({ location, code });
const noContent = () => new HttpResponse(null, { status: 204 });

/** The logged-in user, or an error answer. */
function caller(org: unknown): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return u;
}

/** The caller when they hold the level on the item, else an error answer. */
function allow(org: unknown, item: string, want: 'view' | 'edit'): MUser | Response {
  const u = caller(org);
  if (u instanceof Response) return u;
  return can(u, item, want) ? u : problem(403, 'forbidden');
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

/**
 * Runs a change and undoes it when it left the organization without an enabled
 * administrator, like the server's transaction with checkAdmins.
 */
function guarded(change: () => void): Response | null {
  const before = snapshot();
  change();
  if (activeAdmins() === 0) {
    restore(before);
    syncRoles();
    return problem(409, 'last_org_admin');
  }
  syncRoles();
  return null;
}

// Views -----------------------------------------------------------------------

const groupById = (id: unknown) => st().groups.find((g) => g.id === id);
const roleById = (id: unknown) => st().roles.find((r) => r.id === id);

function subjectOf(type: 'user' | 'group' | 'machine', id: string): Subject {
  if (type === 'machine') {
    const m = machineById(id);
    return { type, id, name: m?.name ?? '', ...(m ? { kind: m.kind } : {}) };
  }
  const name = type === 'user' ? (userById(id)?.username ?? '') : (groupById(id)?.name ?? '');
  return { type, id, name };
}

function roleRef(b: MBinding) {
  if (b.builtin) return { id: b.builtin, name: b.builtin, builtin: true };
  return { id: b.roleId ?? '', name: roleById(b.roleId)?.name ?? '', builtin: false };
}

const roleRank = (r: { id: string; builtin: boolean }) => {
  const i = BUILTIN_ORDER.indexOf(r.id);
  return r.builtin && i >= 0 ? i : BUILTIN_ORDER.length;
};

function userGrants(u: MUser): Grant[] {
  const out: Grant[] = [];
  if (u.instanceAdmin) out.push({ role: { id: 'instance_admin', name: 'instance_admin', builtin: true } });
  let admin = false;
  for (const { binding, via } of bindingsOf(u.id)) {
    const role = roleRef(binding);
    if (role.id === 'org_admin' || role.id === 'auditor') admin = true;
    out.push({ role, binding_id: binding.id, via: via ? { id: via.id, name: via.name } : undefined });
  }
  if (!admin) out.push({ role: { id: 'member', name: 'member', builtin: true } });
  return out.sort((a, b) => roleRank(a.role) - roleRank(b.role));
}

/** Like the server: the email and the login method an administrator changes. */
function memberVersion(u: MUser): string {
  return versionOf(u.email ?? '', loginMethod(u), loginIdp(u)?.id ?? '');
}

function memberSummary(u: MUser): MemberSummary {
  const acc = account(u);
  return {
    id: u.id,
    username: u.username,
    display_name: u.displayName,
    email: u.email ?? undefined,
    roles: userGrants(u),
    groups: groupsOf(u.id).map((g) => ({ id: g.id, name: g.name })),
    mfa: mfaMethods(u),
    login_method: loginMethod(u),
    idp: loginIdp(u),
    disabled: acc.disabled,
    shared: isShared(u.username),
    last_login_at: acc.lastLoginAt ?? undefined,
    joined_at: acc.joinedAt,
    version: memberVersion(u),
  };
}

const grantsTo = (type: 'user' | 'group', id: string) =>
  st().bindings.filter((b) => b.subjectType === type && b.subjectId === id);
const policiesTo = (type: 'user' | 'group', id: string) =>
  st().policies.filter((p) => p.subjectType === type && p.subjectId === id);

function groupSummary(g: MGroup): GroupSummary {
  return {
    id: g.id,
    name: g.name,
    description: g.description,
    member_count: g.members.filter((m) => userById(m.userId)).length,
    role_count: grantsTo('group', g.id).length,
    policy_count: policiesTo('group', g.id).length,
    version: versionOf(g.name, g.description),
  };
}

function policyView(p: MPolicy): Policy {
  const project = db.projects.find((x) => x.name === p.project);
  return {
    id: p.id,
    subject: subjectOf(p.subjectType, p.subjectId),
    project: { id: project?.id ?? '', name: p.project },
    scope: p.scope,
    actions: p.actions,
    expires_at: p.expiresAt,
    single_use: p.singleUse ?? false,
    ...(p.singleUse ? { used: p.used ?? [], objects: objectCount(p) } : {}),
    created_by: p.createdBy ?? '',
    created_at: p.createdAt,
  };
}

/** How many objects a single-use grant's scope covers now, used ones kept. */
function objectCount(p: MPolicy): number {
  const scope = parseScope(p.scope);
  if (!scope) return 1;
  const project = db.projects.find((x) => x.name === p.project);
  let n = 0;
  for (const e of db.envs.filter((x) => x.projectId === project?.id)) {
    for (const k of db.keys.filter((x) => x.envId === e.id && !x.deleted)) {
      if (scopeMatches(scope, e.name, k.folder, k.key)) n++;
    }
  }
  return Math.max(n, p.used?.length ?? 0);
}

const temporary = (p: MPolicy) => Boolean(p.expiresAt || p.singleUse);
/** Expired grants no longer apply; the server takes them back. */
const live = (p: MPolicy) => !p.expiresAt || new Date(p.expiresAt).getTime() > Date.now();

function groupDetail(g: MGroup): GroupDetailOutputBody {
  return {
    group: groupSummary(g),
    members: g.members
      .map((m) => ({ m, u: userById(m.userId) }))
      .filter((x): x is { m: MGroup['members'][number]; u: MUser } => Boolean(x.u))
      .map(({ m, u }) => ({
        id: u.id,
        username: u.username,
        display_name: u.displayName,
        roles: userGrants(u),
        disabled: account(u).disabled,
        added_at: m.addedAt,
      }))
      .sort((a, b) => a.username.toLowerCase().localeCompare(b.username.toLowerCase())),
    roles: grantsTo('group', g.id).map((b) => ({ role: roleRef(b), binding_id: b.id })),
    policies: policiesTo('group', g.id).map(policyView),
  };
}

function customRole(r: MRole): CustomRole {
  const users = new Set<string>();
  const grantees = st()
    .bindings.filter((b) => b.roleId === r.id)
    .map((b) => {
      if (b.subjectType === 'user') users.add(b.subjectId);
      else for (const m of groupById(b.subjectId)?.members ?? []) users.add(m.userId);
      return { binding_id: b.id, subject: subjectOf(b.subjectType, b.subjectId) };
    });
  return {
    id: r.id,
    name: r.name,
    description: r.description,
    permissions: { groups: { ...r.permissions.groups }, items: { ...r.permissions.items } },
    grantees,
    user_count: users.size,
    updated_at: r.updatedAt,
    version: roleVersion(r),
  };
}

function roleVersion(r: MRole): string {
  return versionOf(r.name, r.description, r.permissions);
}

/** Validates a role body like the server; returns the stored form or the field errors. */
function validateRole(body: RoleBody): { name: string; permissions: MRole['permissions'] } | FieldError[] {
  const name = (body.name ?? '').trim();
  const fields: FieldError[] = [];
  if ([...name].length < 1 || [...name].length > 64) fields.push(field('body.name', 'invalid_name'));
  const groups: Record<string, string> = {};
  const items: Record<string, string> = {};
  for (const [g, l] of Object.entries(body.permissions?.groups ?? {})) {
    const loc = `body.permissions.groups.${g}`;
    if (!ORG_GROUPS.includes(g)) fields.push(field(loc, 'unknown_setting'));
    else if (l === 'view' || l === 'edit') groups[g] = l;
    else if (l && l !== 'none') fields.push(field(loc, 'invalid_level'));
  }
  for (const [key, l] of Object.entries(body.permissions?.items ?? {})) {
    const loc = `body.permissions.items.${key}`;
    const [g = '', item = ''] = key.split('.');
    if (!ORG_GROUPS.includes(g) || !GROUP_ITEMS[g]?.includes(item))
      fields.push(field(loc, 'unknown_setting'));
    else if (l === 'view' || l === 'edit') items[key] = l;
    else if (l && l !== 'none') fields.push(field(loc, 'invalid_level'));
  }
  return fields.length ? fields : { name, permissions: { groups, items } };
}

const nameTaken = (location: string) => problem(409, 'name_taken', [field(location, 'name_taken')]);

/** A grantable role id: org_admin, auditor or a custom role. */
function parseRole(id: string): { builtin: BuiltinGrant | null; roleId: string | null; name: string } | null {
  if (id === 'org_admin' || id === 'auditor') return { builtin: id, roleId: null, name: id };
  const r = roleById(id);
  return r ? { builtin: null, roleId: r.id, name: r.name } : null;
}

function resolveSubject(type: string, id: string): string | null {
  if (type === 'user') return userById(id)?.username ?? null;
  if (type === 'group') return groupById(id)?.name ?? null;
  if (type === 'machine') return machineById(id)?.name ?? null;
  return null;
}

function addBinding(
  role: { builtin: BuiltinGrant | null; roleId: string | null },
  type: 'user' | 'group',
  id: string,
) {
  const exists = st().bindings.some(
    (b) =>
      b.builtin === role.builtin && b.roleId === role.roleId && b.subjectType === type && b.subjectId === id,
  );
  if (!exists) st().bindings.push({ id: memberId(), ...role, subjectType: type, subjectId: id });
}

const usernamePattern = /^[A-Za-z0-9._-]{1,64}$/;

export function invitationView(i: MInvitation): Invitation {
  return {
    id: i.id,
    username: i.username,
    email: i.email,
    invited_by: i.by,
    created_at: i.createdAt,
    expires_at: i.expiresAt,
    roles: i.roles.flatMap((id) => {
      const r = parseRole(id);
      return r ? [{ id, name: r.name, builtin: r.builtin !== null }] : [];
    }),
    groups: i.groups.flatMap((id) => {
      const g = groupById(id);
      return g ? [{ id, name: g.name }] : [];
    }),
  };
}

const linkToken = () => `mock${Math.random().toString(36).slice(2)}`;

/** The mock mails nothing: without a mail server set up, the link comes back like on the server. */
function sent(i: MInvitation): InvitationOutputBody {
  const mail_sent = certsState().mail !== null;
  return { ...invitationView(i), mail_sent, token: mail_sent ? undefined : i.token };
}

// Handlers ----------------------------------------------------------------------

export const memberHandlers = [
  // Users ---------------------------------------------------------------------
  http.get(`${API}/members`, ({ params }) => {
    const u = allow(params.org, 'members.users', 'view');
    if (u instanceof Response) return u;
    const members = [...db.users]
      .sort((a, b) => a.username.toLowerCase().localeCompare(b.username.toLowerCase()))
      .map(memberSummary);
    return HttpResponse.json({ members });
  }),

  http.post(`${API}/members`, async ({ params, request }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as CreateMemberInputBody;
    if (body.roles?.length && !can(u, 'members.roles', 'edit')) return problem(403, 'forbidden');
    if (body.groups?.length && !can(u, 'members.groups', 'edit')) return problem(403, 'forbidden');
    const username = body.username.trim();
    const email = (body.email ?? '').trim();
    const fields: FieldError[] = [];
    if (!usernamePattern.test(username)) fields.push(field('body.username', 'invalid_username'));
    if (email && (!email.includes('@') || /\s/.test(email)))
      fields.push(field('body.email', 'invalid_email'));
    const sso = body.login_method === 'sso';
    const idp = sso ? idpById(body.idp) : undefined;
    if (!sso && [...(body.password ?? '')].length < 10)
      fields.push(field('body.password', 'password_too_short'));
    if (sso && body.password) fields.push(field('body.password', 'password_not_allowed'));
    if (sso && !idp) fields.push(field('body.idp', 'idp_not_found'));
    if (sso && !email) fields.push(field('body.email', 'email_required'));
    const waiting = (x: MUser) =>
      ssoState().logins[x.id] === idp?.id && x.email?.toLowerCase() === email.toLowerCase();
    if (idp && email && db.users.some(waiting)) fields.push(field('body.email', 'email_taken'));
    const roles: { builtin: BuiltinGrant | null; roleId: string | null }[] = [];
    (body.roles ?? []).forEach((id, i) => {
      if (id === 'member') return;
      const r = parseRole(id);
      if (!r) fields.push(field(`body.roles[${i}]`, 'role_not_found'));
      else roles.push({ builtin: r.builtin, roleId: r.roleId });
    });
    const groups: MGroup[] = [];
    (body.groups ?? []).forEach((id, i) => {
      const g = groupById(id);
      if (!g) fields.push(field(`body.groups[${i}]`, 'group_not_found'));
      else groups.push(g);
    });
    if (fields.length) return invalid(fields);
    if (userByName(username)) return nameTaken('body.username');

    const created: MUser = {
      id: newId(),
      username,
      displayName: (body.display_name ?? '').trim(),
      email: email || null,
      emailVerified: false,
      password: sso ? '' : (body.password ?? ''),
      totp: false,
      instanceAdmin: false,
      role: 'member',
    };
    db.users.push(created);
    account(created);
    if (idp) setLoginIdp(created.id, idp.id);
    for (const r of roles) addBinding(r, 'user', created.id);
    const now = new Date().toISOString();
    for (const g of groups) g.members.push({ userId: created.id, addedAt: now });
    syncRoles();
    record(
      u.username,
      'member.create',
      'user',
      username,
      idp ? { login_method: 'sso', idp: idp.name } : { login_method: 'local' },
    );
    return HttpResponse.json(memberSummary(created), { status: 201 });
  }),

  // Like internal/members/invitations.go. Nobody answers these: the mock has no session outside Acme.
  http.get(`${API}/invitations`, ({ params }) => {
    const u = allow(params.org, 'members.users', 'view');
    if (u instanceof Response) return u;
    return HttpResponse.json<InvitationsOutputBody>({ invitations: st().invitations.map(invitationView) });
  }),

  http.post(`${API}/invitations`, async ({ params, request }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as CreateInvitationInputBody;
    if (body.roles?.length && !can(u, 'members.roles', 'edit')) return problem(403, 'forbidden');
    if (body.groups?.length && !can(u, 'members.groups', 'edit')) return problem(403, 'forbidden');
    const email = (body.email ?? '').trim();
    const username = (body.username ?? '').trim().toLowerCase();
    if (email) {
      const same = (x: string | null | undefined) => x?.toLowerCase() === email.toLowerCase();
      if (!isEmail(email)) return invalid([field('body.email', 'invalid_email')]);
      if (db.users.some((x) => same(x.email))) return invalid([field('body.email', 'already_member')]);
      if (st().invitations.some((i) => same(i.email)))
        return invalid([field('body.email', 'already_invited')]);
    } else {
      if (userByName(username)) return invalid([field('body.username', 'already_member')]);
      if (!OUTSIDERS.includes(username)) return invalid([field('body.username', 'user_not_found')]);
      if (st().invitations.some((i) => i.username === username))
        return invalid([field('body.username', 'already_invited')]);
    }
    const now = Date.now();
    const made: MInvitation = {
      id: memberId(),
      ...(email ? { email, token: linkToken() } : { username }),
      roles: body.roles ?? [],
      groups: body.groups ?? [],
      by: u.username,
      createdAt: new Date(now).toISOString(),
      expiresAt: new Date(now + 7 * 86_400_000).toISOString(),
    };
    st().invitations.unshift(made);
    record(u.username, 'member.invite', 'user', email || username);
    return HttpResponse.json(sent(made), { status: 201 });
  }),

  http.post(`${API}/invitations/:id/resend`, ({ params }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const i = st().invitations.find((x) => x.id === params.id && x.email);
    if (!i) return problem(404, 'not_found');
    i.token = linkToken();
    i.expiresAt = new Date(Date.now() + 7 * 86_400_000).toISOString();
    record(u.username, 'member.invite', 'user', i.email ?? '');
    return HttpResponse.json(sent(i));
  }),

  http.delete(`${API}/invitations/:id`, ({ params }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const at = st().invitations.findIndex((i) => i.id === params.id);
    const [gone] = at < 0 ? [] : st().invitations.splice(at, 1);
    if (!gone) return problem(404, 'not_found');
    record(u.username, 'member.invite_withdraw', 'user', gone.email ?? gone.username ?? '');
    return noContent();
  }),

  http.get(`${API}/members/:user`, ({ params }) => {
    const u = allow(params.org, 'members.users', 'view');
    if (u instanceof Response) return u;
    const m = userByName(String(params.user));
    if (!m) return problem(404, 'not_found');
    const policies: PolicyGrant[] = [];
    const groups = groupsOf(m.id);
    for (const p of st().policies.filter(live)) {
      if (p.subjectType === 'user' && p.subjectId === m.id) policies.push(policyView(p));
      else if (p.subjectType === 'group') {
        const g = groups.find((x) => x.id === p.subjectId);
        if (g) policies.push({ ...policyView(p), via: { id: g.id, name: g.name } });
      }
    }
    return HttpResponse.json<MemberDetailOutputBody>({
      member: memberSummary(m),
      groups: groups.map(groupSummary),
      policies,
      permissions: settingsOf(m.id),
      is_self: m.id === u.id,
    });
  }),

  ...(['disable', 'enable'] as const).map((verb) =>
    http.post(`${API}/members/:user/${verb}`, ({ params }) => {
      const u = allow(params.org, 'members.users', 'edit');
      if (u instanceof Response) return u;
      const m = userByName(String(params.user));
      if (!m) return problem(404, 'not_found');
      if (m.id === u.id) return problem(409, 'self_not_allowed');
      if (m.instanceAdmin && !u.instanceAdmin) return problem(403, 'forbidden');
      const disable = verb === 'disable';
      if (account(m).disabled === disable) return noContent();
      const err = guarded(() => {
        account(m).disabled = disable;
      });
      if (err) return err;
      record(u.username, `member.${verb}`, 'user', m.username);
      return noContent();
    }),
  ),

  // Like changeLoginMethod in internal/members/loginmethod.go.
  http.put(`${API}/members/:user/login-method`, async ({ params, request }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const m = userByName(String(params.user));
    if (!m) return problem(404, 'not_found');
    if (m.id === u.id) return problem(409, 'self_not_allowed');
    if (m.instanceAdmin && !u.instanceAdmin) return problem(403, 'forbidden');
    // Like guardAdminLogin: only an organization administrator changes another's login method.
    if (holdsBuiltin(m.id, 'org_admin') && !holdsBuiltin(u.id, 'org_admin')) return problem(403, 'forbidden');
    if (isShared(m.username) && !u.instanceAdmin) return problem(409, 'account_shared');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const body = (await request.json()) as ChangeLoginMethodInputBody;
    const refused = staleAnswer(body.version, memberVersion(m));
    if (refused) return refused;
    const sso = body.login_method === 'sso';
    const idp = sso ? idpById(body.idp) : undefined;
    const fields: FieldError[] = [];
    if (!sso && [...(body.password ?? '')].length < 10)
      fields.push(field('body.password', 'password_too_short'));
    if (sso && body.password) fields.push(field('body.password', 'password_not_allowed'));
    if (sso && !idp) fields.push(field('body.idp', 'idp_not_found'));
    if (fields.length) return invalid(fields);
    const before = { method: loginMethod(m), idp: loginIdp(m) };
    const same = idp ? before.idp?.id === idp.id : before.method === 'local';
    if (same) return problem(409, 'login_method_unchanged');
    const email = (m.email ?? '').trim().toLowerCase();
    if (idp && !email) return problem(409, 'email_required');
    const waiting = (x: MUser) =>
      ssoState().logins[x.id] === idp?.id && x.email?.trim().toLowerCase() === email;
    if (idp && db.users.some(waiting)) return problem(409, 'email_taken');

    if (idp) {
      m.password = '';
      setLoginIdp(m.id, idp.id);
    } else {
      m.password = body.password ?? '';
      clearLoginIdp(m.id);
    }
    record(u.username, 'member.login_method_change', 'user', m.username, {
      from_method: before.method,
      ...(before.idp && { from_idp: before.idp.name }),
      to_method: idp ? 'sso' : 'local',
      ...(idp && { to_idp: idp.name }),
    });
    return HttpResponse.json(memberSummary(m));
  }),

  // Like changeEmail in internal/members/email.go. The mock does not track
  // first logins through a provider: every user of the provider counts as
  // waiting for one, as when adding a user.
  http.put(`${API}/members/:user/email`, async ({ params, request }) => {
    const u = allow(params.org, 'members.users', 'edit');
    if (u instanceof Response) return u;
    const m = userByName(String(params.user));
    if (!m) return problem(404, 'not_found');
    if (m.id === u.id) return problem(409, 'self_not_allowed');
    if (m.instanceAdmin && !u.instanceAdmin) return problem(403, 'forbidden');
    if (isShared(m.username) && !u.instanceAdmin) return problem(409, 'account_shared');
    const sent = (await request.json()) as { email: string; version?: string };
    const refused = staleAnswer(sent.version, memberVersion(m));
    if (refused) return refused;
    const email = sent.email.trim();
    const idp = loginIdp(m);
    if (!email && idp) return invalid([field('body.email', 'email_required')]);
    if (email && !isEmail(email)) return invalid([field('body.email', 'invalid_email')]);
    const before = m.email ?? '';
    if (email === before) return HttpResponse.json(memberSummary(m));
    const waiting = (x: MUser) =>
      x.id !== m.id &&
      ssoState().logins[x.id] === idp?.id &&
      x.email?.trim().toLowerCase() === email.toLowerCase();
    if (idp && db.users.some(waiting)) return invalid([field('body.email', 'email_taken')]);
    m.email = email || null;
    m.emailVerified = false;
    record(u.username, 'member.email_change', 'user', m.username, { from_email: before, to_email: email });
    return HttpResponse.json(memberSummary(m));
  }),

  // Groups --------------------------------------------------------------------
  http.get(`${API}/groups`, ({ params }) => {
    const u = allow(params.org, 'members.groups', 'view');
    if (u instanceof Response) return u;
    const groups = [...st().groups]
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map(groupSummary);
    return HttpResponse.json({ groups });
  }),

  http.post(`${API}/groups`, async ({ params, request }) => {
    const u = allow(params.org, 'members.groups', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as CreateGroupInputBody;
    const name = (body.name ?? '').trim();
    const fields: FieldError[] = [];
    if ([...name].length < 1 || [...name].length > 64) fields.push(field('body.name', 'invalid_name'));
    const members: MUser[] = [];
    (body.members ?? []).forEach((n, i) => {
      const m = userByName(n);
      if (!m) fields.push(field(`body.members[${i}]`, 'not_a_member'));
      else if (!members.includes(m)) members.push(m);
    });
    if (fields.length) return invalid(fields);
    if (st().groups.some((g) => g.name === name)) return nameTaken('body.name');
    const now = new Date().toISOString();
    const g: MGroup = {
      id: memberId(),
      name,
      description: (body.description ?? '').trim(),
      members: members.map((m) => ({ userId: m.id, addedAt: now })),
    };
    st().groups.push(g);
    record(u.username, 'group.create', 'group', name);
    return HttpResponse.json(groupDetail(g), { status: 201 });
  }),

  http.get(`${API}/groups/:group`, ({ params }) => {
    const u = allow(params.org, 'members.groups', 'view');
    if (u instanceof Response) return u;
    const g = groupById(params.group);
    return g ? HttpResponse.json(groupDetail(g)) : problem(404, 'not_found');
  }),

  http.patch(`${API}/groups/:group`, async ({ params, request }) => {
    const u = allow(params.org, 'members.groups', 'edit');
    if (u instanceof Response) return u;
    const g = groupById(params.group);
    if (!g) return problem(404, 'not_found');
    const body = (await request.json()) as UpdateGroupInputBody;
    const refused = staleAnswer(body.version, versionOf(g.name, g.description));
    if (refused) return refused;
    let name = g.name;
    if (body.name !== undefined) {
      name = body.name.trim();
      if ([...name].length < 1 || [...name].length > 64) return invalid([field('body.name', 'invalid_name')]);
      if (st().groups.some((x) => x.id !== g.id && x.name === name)) return nameTaken('body.name');
    }
    const previous = g.name;
    g.name = name;
    if (body.description !== undefined) g.description = body.description.trim();
    record(u.username, 'group.update', 'group', name, { previous_name: previous });
    return HttpResponse.json(groupDetail(g));
  }),

  http.delete(`${API}/groups/:group`, ({ params }) => {
    const u = allow(params.org, 'members.groups', 'edit');
    if (u instanceof Response) return u;
    const g = groupById(params.group);
    if (!g) return problem(404, 'not_found');
    const err = guarded(() => {
      const s = st();
      s.bindings = s.bindings.filter((b) => !(b.subjectType === 'group' && b.subjectId === g.id));
      s.policies = s.policies.filter((p) => !(p.subjectType === 'group' && p.subjectId === g.id));
      s.groups = s.groups.filter((x) => x.id !== g.id);
    });
    if (err) return err;
    record(u.username, 'group.delete', 'group', g.name);
    return noContent();
  }),

  http.post(`${API}/groups/:group/members`, async ({ params, request }) => {
    const u = allow(params.org, 'members.groups', 'edit');
    if (u instanceof Response) return u;
    const g = groupById(params.group);
    if (!g) return problem(404, 'not_found');
    const body = (await request.json()) as GroupMemberInputBody;
    const m = userByName(body.user ?? '');
    if (!m) return invalid([field('body.user', 'not_a_member')]);
    if (!g.members.some((x) => x.userId === m.id)) {
      g.members.push({ userId: m.id, addedAt: new Date().toISOString() });
      syncRoles();
    }
    record(u.username, 'group.member_add', 'group', g.name, { user: m.username });
    return noContent();
  }),

  http.delete(`${API}/groups/:group/members/:user`, ({ params }) => {
    const u = allow(params.org, 'members.groups', 'edit');
    if (u instanceof Response) return u;
    const g = groupById(params.group);
    if (!g) return problem(404, 'not_found');
    const m = userByName(String(params.user));
    if (!m || !g.members.some((x) => x.userId === m.id)) return problem(404, 'not_found');
    const err = guarded(() => {
      const target = groupById(g.id);
      if (target) target.members = target.members.filter((x) => x.userId !== m.id);
    });
    if (err) return err;
    record(u.username, 'group.member_remove', 'group', g.name, { user: m.username });
    return noContent();
  }),

  // Roles ---------------------------------------------------------------------
  http.get(`${API}/roles`, ({ params }) => {
    const u = allow(params.org, 'members.roles', 'view');
    if (u instanceof Response) return u;
    const builtin: BuiltinRole[] = BUILTIN_ORDER.map((id) => {
      let grantees: BuiltinRole['grantees'] = [];
      if (id === 'instance_admin') {
        grantees = db.users.filter((x) => x.instanceAdmin).map((x) => ({ subject: subjectOf('user', x.id) }));
      } else if (id === 'member') {
        grantees = db.users
          .filter((x) => userGrants(x).some((g) => g.role.id === 'member'))
          .map((x) => ({ subject: subjectOf('user', x.id) }));
      } else {
        grantees = st()
          .bindings.filter((b) => b.builtin === id)
          .map((b) => ({ binding_id: b.id, subject: subjectOf(b.subjectType, b.subjectId) }));
      }
      return { id: id as BuiltinRole['id'], grantees };
    });
    const custom = [...st().roles]
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map(customRole);
    const catalog = ORG_GROUPS.map((g) => ({ group: g, items: GROUP_ITEMS[g] ?? [] }));
    return HttpResponse.json({ builtin, custom, catalog });
  }),

  http.post(`${API}/roles`, async ({ params, request }) => {
    const u = allow(params.org, 'members.roles', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as RoleBody;
    const v = validateRole(body);
    if (Array.isArray(v)) return invalid(v);
    if (st().roles.some((r) => r.name === v.name)) return nameTaken('body.name');
    const r: MRole = {
      id: memberId(),
      name: v.name,
      description: (body.description ?? '').trim(),
      permissions: v.permissions,
      updatedAt: new Date().toISOString(),
    };
    st().roles.push(r);
    record(u.username, 'role.create', 'role', r.name);
    return HttpResponse.json(customRole(r), { status: 201 });
  }),

  http.get(`${API}/roles/:role`, ({ params }) => {
    const u = allow(params.org, 'members.roles', 'view');
    if (u instanceof Response) return u;
    const r = roleById(params.role);
    return r ? HttpResponse.json(customRole(r)) : problem(404, 'not_found');
  }),

  http.put(`${API}/roles/:role`, async ({ params, request }) => {
    const u = allow(params.org, 'members.roles', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as UpdateRoleInputBody;
    const v = validateRole(body);
    if (Array.isArray(v)) return invalid(v);
    const r = roleById(params.role);
    if (!r) return problem(404, 'not_found');
    const refused = staleAnswer(body.version, roleVersion(r));
    if (refused) return refused;
    if (st().roles.some((x) => x.id !== r.id && x.name === v.name)) return nameTaken('body.name');
    r.name = v.name;
    r.description = (body.description ?? '').trim();
    r.permissions = v.permissions;
    r.updatedAt = new Date().toISOString();
    record(u.username, 'role.update', 'role', r.name);
    return HttpResponse.json(customRole(r));
  }),

  http.delete(`${API}/roles/:role`, ({ params }) => {
    const u = allow(params.org, 'members.roles', 'edit');
    if (u instanceof Response) return u;
    const r = roleById(params.role);
    if (!r) return problem(404, 'not_found');
    const s = st();
    s.bindings = s.bindings.filter((b) => b.roleId !== r.id);
    s.roles = s.roles.filter((x) => x.id !== r.id);
    record(u.username, 'role.delete', 'role', r.name);
    return noContent();
  }),

  http.post(`${API}/role-bindings`, async ({ params, request }) => {
    const u = allow(params.org, 'members.roles', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as GrantRoleInputBody;
    const fields: FieldError[] = [];
    const role = parseRole(body.role);
    if (!role) fields.push(field('body.role', 'role_not_found'));
    const subject = resolveSubject(body.subject_type, body.subject_id);
    if (!subject) fields.push(field('body.subject_id', 'subject_not_found'));
    if (!role || !subject) return invalid(fields);
    addBinding(role, body.subject_type, body.subject_id);
    syncRoles();
    record(u.username, 'role.grant', 'role', role.name, { subject_type: body.subject_type, subject });
    return noContent();
  }),

  http.delete(`${API}/role-bindings/:binding`, ({ params }) => {
    const u = allow(params.org, 'members.roles', 'edit');
    if (u instanceof Response) return u;
    const b = st().bindings.find((x) => x.id === params.binding);
    if (!b) return problem(404, 'not_found');
    const err = guarded(() => {
      const s = st();
      s.bindings = s.bindings.filter((x) => x.id !== b.id);
    });
    if (err) return err;
    record(u.username, 'role.revoke', 'role', roleRef(b).name, {
      subject_type: b.subjectType,
      subject: subjectOf(b.subjectType, b.subjectId).name,
    });
    return noContent();
  }),

  // Path policies ---------------------------------------------------------------
  http.get(`${API}/policies`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    let onlyTemporary = new URL(request.url).searchParams.get('temporary') === 'true';
    if (!can(u, 'members.policies', 'view')) {
      if (!can(u, 'members.jit', 'view')) return problem(403, 'forbidden');
      onlyTemporary = true;
    }
    const list = st()
      .policies.filter(live)
      .filter((p) => !onlyTemporary || temporary(p));
    return HttpResponse.json({ policies: list.map(policyView) });
  }),

  http.post(`${API}/policies`, async ({ params, request }) => {
    const u = allow(params.org, 'members.policies', 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as CreatePolicyInputBody;
    const fields: FieldError[] = [];
    const subject = resolveSubject(body.subject_type, body.subject_id);
    if (!subject) fields.push(field('body.subject_id', 'subject_not_found'));
    const project = db.projects.find((p) => p.name === body.project);
    if (!project) fields.push(field('body.project', 'not_found'));
    const envs = project ? db.envs.filter((e) => e.projectId === project.id).map((e) => e.name) : [];
    const kind = resourceKind(body.scope ?? '');
    const resource = kind ? parseResourceScope(body.scope ?? '') : null;
    const scope = kind ? null : parseScope(body.scope ?? '');
    if (kind) {
      if (!resource) fields.push(field('body.scope', 'invalid_scope'));
      else if (project && resource.name !== '*') {
        if (kind === 'kms' && !kmsKeyExists(project.name, resource.name))
          fields.push(field('body.scope', 'kms_key_not_found'));
        if (kind === 'cert' && !certExists(project.name, resource.name))
          fields.push(field('body.scope', 'certificate_not_found'));
        if (kind === 'tpl' && !templateExists(project.name, resource.name))
          fields.push(field('body.scope', 'template_not_found'));
        if (kind === 'db' && !projectDatabases(project.name).includes(resource.name))
          fields.push(field('body.scope', 'database_not_found'));
      }
    } else if (!scope) fields.push(field('body.scope', 'invalid_scope'));
    else if (project && scope.env !== '*' && !envs.includes(scope.env))
      fields.push(field('body.scope', 'environment_not_found'));
    const allowed = kind ? RESOURCE_ACTIONS[kind] : ACTIONS;
    (body.actions ?? []).forEach((a, i) => {
      if (!allowed.includes(a)) fields.push(field(`body.actions[${i}]`, 'invalid_action'));
      else if ((kind === 'kms' || kind === 'db') && a === 'manage' && body.subject_type === 'machine')
        fields.push(field(`body.actions[${i}]`, 'machine_cannot_manage'));
    });
    if (!body.actions?.length) fields.push(field('body.actions', 'invalid_action'));
    if (body.expires_at && new Date(body.expires_at).getTime() <= Date.now())
      fields.push(field('body.expires_at', 'expiry_in_past'));
    if (body.single_use && body.actions?.includes('manage'))
      fields.push(field('body.single_use', 'single_use_manage'));
    if (fields.length || (!scope && !resource) || !project) return invalid(fields);
    const p: MPolicy = {
      id: memberId(),
      subjectType: body.subject_type,
      subjectId: body.subject_id,
      project: project.name,
      scope: scope ? scopeString(scope) : `${kind}:${resource?.name}`,
      actions: allowed.filter((a) => body.actions.includes(a)),
      createdAt: new Date().toISOString(),
      createdBy: u.username,
      expiresAt: body.expires_at ?? undefined,
      singleUse: body.single_use ?? false,
    };
    st().policies.push(p);
    record(u.username, 'policy.create', 'project', project.name, {
      subject_type: p.subjectType,
      subject,
      scope: p.scope,
      actions: p.actions,
      ...(p.expiresAt ? { expires_at: p.expiresAt } : {}),
      ...(p.singleUse ? { single_use: true } : {}),
    });
    return HttpResponse.json(policyView(p), { status: 201 });
  }),

  http.delete(`${API}/policies/:policy`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const p = st().policies.find((x) => x.id === params.policy && live(x));
    if (!p) return problem(404, 'not_found');
    if (!can(u, 'members.policies', 'edit') && !(temporary(p) && can(u, 'members.jit', 'edit')))
      return problem(403, 'forbidden');
    const s = st();
    s.policies = s.policies.filter((x) => x.id !== p.id);
    record(u.username, 'policy.delete', 'project', p.project, {
      subject_type: p.subjectType,
      subject: subjectOf(p.subjectType, p.subjectId).name,
      scope: p.scope,
      actions: p.actions,
    });
    return noContent();
  }),

  http.get(`${API}/scope-preview`, ({ params, request }) => {
    const u = allow(params.org, 'members.policies', 'edit');
    if (u instanceof Response) return u;
    const q = new URL(request.url).searchParams;
    const project = db.projects.find((p) => p.name === q.get('project'));
    if (!project) return problem(404, 'not_found');
    const scope = parseScope(q.get('scope') ?? '');
    if (!scope) return invalid([field('query.scope', 'invalid_scope')]);
    const envs = db.envs.filter((e) => e.projectId === project.id);
    const out: ScopePreviewOutputBody = { count: 0, keys: [], environments: envs.map((e) => e.name) };
    for (const e of envs) {
      const keys = db.keys
        .filter((k) => k.envId === e.id && !k.deleted)
        .sort((a, b) => a.folder.localeCompare(b.folder) || a.key.localeCompare(b.key));
      for (const k of keys) {
        if (!scopeMatches(scope, e.name, k.folder, k.key)) continue;
        out.count++;
        if (out.keys.length < 200) out.keys.push({ environment: e.name, folder: k.folder, key: k.key });
      }
    }
    return HttpResponse.json(out);
  }),
];
