/**
 * Mock state of 成员与权限: user groups, custom roles, role grants and path
 * policies. Users themselves live in the shared mock database; this file adds
 * what the member pages need on top and follows the server's rules.
 */
import type { MUser } from './db';
import { db } from './handlers';

export type BuiltinGrant = 'org_admin' | 'auditor';

export interface MAccount {
  disabled: boolean;
  joinedAt: string;
  lastLoginAt: string | null;
}

export interface MGroup {
  id: string;
  name: string;
  description: string;
  /** User ids with the time they joined. */
  members: { userId: string; addedAt: string }[];
}

export interface MRole {
  id: string;
  name: string;
  description: string;
  permissions: { groups: Record<string, string>; items: Record<string, string> };
  updatedAt: string;
}

export interface MBinding {
  id: string;
  builtin: BuiltinGrant | null;
  roleId: string | null;
  subjectType: 'user' | 'group';
  subjectId: string;
}

export interface MPolicy {
  id: string;
  subjectType: 'user' | 'group' | 'machine';
  subjectId: string;
  project: string;
  scope: string;
  actions: string[];
  createdAt: string;
  /** A temporary grant (临时授权) is taken back at expiresAt, or after one use. */
  expiresAt?: string;
  singleUse?: boolean;
  createdBy?: string;
  /** Single-use grants: the objects used, as prod:/db/PASSWORD. */
  used?: string[];
}

export interface MembersState {
  /** Per user id. Users missing here are enabled and joined now. */
  accounts: Record<string, MAccount>;
  groups: MGroup[];
  roles: MRole[];
  bindings: MBinding[];
  policies: MPolicy[];
  invitations: MInvitation[];
}

/** An open invitation to Acme. */
export interface MInvitation {
  id: string;
  /** Either an account outside Acme, or the invited email with the token of its link. */
  username?: string;
  email?: string;
  token?: string;
  roles: string[];
  groups: string[];
  by: string;
  createdAt: string;
  expiresAt: string;
}

/** Settings groups and items, in display order; the server's catalog. */
export const GROUP_ITEMS: Record<string, string[]> = {
  instance: ['root_key', 'backup', 'idp', 'limits'],
  members: ['users', 'groups', 'roles', 'machine', 'policies', 'jit'],
  secrets: ['projects', 'file_size_limit'],
  certificates: ['hosted', 'expiry_reminders', 'private_ca'],
  kms: ['signing_keys'],
  approvals: ['protection', 'requests'],
  sync: ['targets', 'databases', 'gateways'],
  audit: ['logs'],
};

/** Groups a role inside an organization can hold. */
export const ORG_GROUPS = ['members', 'secrets', 'certificates', 'kms', 'approvals', 'sync', 'audit'];

let seq = 0;
/** Ids of member objects; a prefix of their own keeps them apart from the shared database's ids. */
export function memberId(): string {
  seq++;
  return `10000000-0000-4000-8000-${seq.toString(16).padStart(12, '0')}`;
}

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

function seed(): MembersState {
  seq = 0;
  const user = (name: string) => db.users.find((u) => u.username === name);
  const accounts: Record<string, MAccount> = {};
  const history: Record<string, [number, number | null]> = {
    alice: [400 * DAY, 2 * 60_000],
    bob: [280 * DAY, 2 * HOUR],
    carol: [150 * DAY, 26 * HOUR],
    dave: [40 * DAY, null],
  };
  for (const u of db.users) {
    const [joined, login] = history[u.username] ?? [10 * DAY, null];
    accounts[u.id] = {
      disabled: false,
      joinedAt: ago(joined),
      lastLoginAt: login === null ? null : ago(login),
    };
  }

  const bindings: MBinding[] = [];
  for (const u of db.users) {
    if (u.role === 'org_admin' || u.role === 'auditor') {
      bindings.push({ id: memberId(), builtin: u.role, roleId: null, subjectType: 'user', subjectId: u.id });
    }
  }

  const groups: MGroup[] = [];
  const group = (name: string, description: string, names: string[], days: number) => {
    const g: MGroup = {
      id: memberId(),
      name,
      description,
      members: names
        .map((n) => user(n))
        .filter((u): u is MUser => Boolean(u))
        .map((u) => ({ userId: u.id, addedAt: ago(days * DAY) })),
    };
    groups.push(g);
    return g;
  };
  const backend = group('后端组', '支付与数据服务的后端开发', ['alice', 'bob'], 120);
  const ops = group('运维组', '发版与线上环境维护', ['bob', 'dave'], 60);

  const release: MRole = {
    id: memberId(),
    name: '发版负责人',
    description: '管理 KMS 签名密钥，处理发版相关的审批',
    permissions: {
      groups: { kms: 'edit' },
      items: { 'approvals.requests': 'edit', 'secrets.projects': 'view', 'certificates.hosted': 'view' },
    },
    updatedAt: ago(20 * DAY),
  };
  bindings.push({
    id: memberId(),
    builtin: null,
    roleId: release.id,
    subjectType: 'group',
    subjectId: ops.id,
  });

  const policies: MPolicy[] = [];
  const policy = (
    subjectType: 'user' | 'group',
    subjectId: string | undefined,
    project: string,
    scope: string,
    actions: string[],
    days: number,
    temporary: Pick<MPolicy, 'expiresAt' | 'singleUse' | 'used'> = {},
  ) => {
    if (!subjectId || !db.projects.some((p) => p.name === project)) return;
    policies.push({
      id: memberId(),
      subjectType,
      subjectId,
      project,
      scope,
      actions,
      createdAt: ago(days * DAY),
      createdBy: 'alice',
      ...temporary,
    });
  };
  policy('group', backend.id, 'payment-api', 'dev:/*', ['list', 'read', 'write', 'delete', 'rollback'], 90);
  policy('group', backend.id, 'payment-api', 'prod:/stripe/*', ['list', 'read'], 80);
  policy('group', backend.id, 'web-app', 'dev:/*', ['list', 'read', 'write'], 70);
  policy('group', ops.id, 'data-pipeline', 'prod:/*', ['list'], 50);
  policy('user', user('bob')?.id, 'shared', 'prod:/ai/OPENAI_API_KEY', ['read'], 10);
  policy('user', user('bob')?.id, 'payment-api', 'prod:/stripe/*', ['list', 'read'], 0, {
    expiresAt: new Date(Date.now() + 2 * DAY + 3_600_000).toISOString(),
  });
  policy('group', ops.id, 'data-pipeline', 'prod:/*', ['read'], 0, {
    expiresAt: new Date(Date.now() + 4.5 * 3_600_000).toISOString(),
    singleUse: true,
    used: ['prod:/DATABASE_URL'],
  });

  const invitations: MInvitation[] = [
    {
      id: memberId(),
      email: 'iris@partner.example',
      token: 'demo-invite',
      roles: ['auditor'],
      groups: [],
      by: 'alice',
      createdAt: ago(HOUR),
      expiresAt: ago(-7 * DAY + HOUR),
    },
    {
      id: memberId(),
      username: 'heidi',
      roles: [],
      groups: [backend.id],
      by: 'alice',
      createdAt: ago(DAY),
      expiresAt: ago(-6 * DAY + HOUR),
    },
  ];
  return { accounts, groups, roles: [release], bindings, policies, invitations };
}

let state: MembersState | null = null;

/** The current state, seeded on first use from the shared database. */
export function st(): MembersState {
  state ??= seed();
  return state;
}

/** Starts over from the seed; call next to the shared database's reset. */
export function resetMembers() {
  state = null;
  seq = 0;
}

/** Replaces the state, to undo a change that broke a rule. */
export function restore(snapshot: MembersState) {
  state = snapshot;
}

export function snapshot(): MembersState {
  return structuredClone(st());
}

export function account(u: MUser): MAccount {
  const s = st();
  s.accounts[u.id] ??= { disabled: false, joinedAt: new Date().toISOString(), lastLoginAt: null };
  return s.accounts[u.id] as MAccount;
}

export const userById = (id: string) => db.users.find((u) => u.id === id);
export const userByName = (name: string) =>
  db.users.find((u) => u.username.toLowerCase() === name.trim().toLowerCase());

const byName = (a: { name: string }, b: { name: string }) =>
  a.name.toLowerCase().localeCompare(b.name.toLowerCase());

/** Groups the user belongs to, sorted by name. */
export function groupsOf(userId: string): MGroup[] {
  return st()
    .groups.filter((g) => g.members.some((m) => m.userId === userId))
    .sort(byName);
}

/** Role grants that apply to a user, directly or through one of their groups. */
export function bindingsOf(userId: string): { binding: MBinding; via: MGroup | null }[] {
  const groups = groupsOf(userId);
  const out: { binding: MBinding; via: MGroup | null }[] = [];
  for (const b of st().bindings) {
    if (b.subjectType === 'user' && b.subjectId === userId) out.push({ binding: b, via: null });
    else if (b.subjectType === 'group') {
      const g = groups.find((x) => x.id === b.subjectId);
      if (g) out.push({ binding: b, via: g });
    }
  }
  return out;
}

export function holdsBuiltin(userId: string, role: BuiltinGrant): boolean {
  return bindingsOf(userId).some((x) => x.binding.builtin === role);
}

const RANK: Record<string, number> = { none: 0, view: 1, edit: 2 };
const lvl = (v: string | undefined) => (v === 'edit' || v === 'view' ? v : 'none');

/** The settings permission a user ends up with, per item: the server's snapshot. */
export function settingsOf(userId: string): Record<string, 'view' | 'edit'> {
  const groups: Record<string, string> = {};
  const items: Record<string, string> = {};
  const grant = (map: Record<string, string>, key: string, l: string) => {
    if ((RANK[l] ?? 0) > (RANK[lvl(map[key])] ?? 0)) map[key] = l;
  };
  if (userById(userId)?.instanceAdmin) grant(groups, 'instance', 'edit');
  for (const { binding } of bindingsOf(userId)) {
    if (binding.builtin === 'org_admin') for (const g of ORG_GROUPS) grant(groups, g, 'edit');
    else if (binding.builtin === 'auditor') for (const g of ORG_GROUPS) grant(groups, g, 'view');
    else {
      const r = st().roles.find((x) => x.id === binding.roleId);
      if (!r) continue;
      for (const [g, l] of Object.entries(r.permissions.groups))
        if (ORG_GROUPS.includes(g)) grant(groups, g, lvl(l));
      for (const [k, l] of Object.entries(r.permissions.items)) grant(items, k, lvl(l));
    }
  }
  const out: Record<string, 'view' | 'edit'> = {};
  for (const g of Object.keys(GROUP_ITEMS).sort()) {
    for (const item of GROUP_ITEMS[g] ?? []) {
      const key = `${g}.${item}`;
      const a = lvl(groups[g]);
      const b = lvl(items[key]);
      const best = (RANK[a] ?? 0) >= (RANK[b] ?? 0) ? a : b;
      if (best !== 'none') out[key] = best;
    }
  }
  return out;
}

/** Whether the user holds at least the level on a settings item. */
export function can(u: MUser, item: string, want: 'view' | 'edit'): boolean {
  return (RANK[settingsOf(u.id)[item] ?? 'none'] ?? 0) >= (RANK[want] ?? 0);
}

/** Enabled users holding organization administrator, directly or through a group. */
export function activeAdmins(): number {
  return db.users.filter((u) => !account(u).disabled && holdsBuiltin(u.id, 'org_admin')).length;
}

/**
 * Keeps the shared mock's single role per user in step with the grants, so the
 * rest of the mock API sees the change: organization administrator wins over
 * auditor, everyone else is a member.
 */
export function syncRoles() {
  for (const u of db.users) {
    u.role = holdsBuiltin(u.id, 'org_admin')
      ? 'org_admin'
      : holdsBuiltin(u.id, 'auditor')
        ? 'auditor'
        : 'member';
  }
}
