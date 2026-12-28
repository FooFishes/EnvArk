/**
 * In-memory data behind the mock API used by `pnpm dev` and tests. It follows
 * the same rules as the server closely enough to exercise every page.
 */

export type ValueType = 'text' | 'multiline' | 'file';
export type Op = 'create' | 'update' | 'delete' | 'rollback';

export interface MUser {
  id: string;
  username: string;
  displayName: string;
  email: string | null;
  emailVerified: boolean;
  language?: 'en' | 'zh-CN';
  password: string;
  totp: boolean;
  instanceAdmin: boolean;
  role: 'org_admin' | 'auditor' | 'member';
}

export interface MVersion {
  version: number;
  op: Op;
  key: string;
  valueType: ValueType;
  value: string;
  fileName: string | null;
  refId: string | null;
  refLabel: string | null;
  at: string;
  by: string;
  changesetId: string;
}

export interface MKey {
  id: string;
  envId: string;
  folder: string;
  key: string;
  version: number;
  valueType: ValueType;
  /** Text value, or base64 for files. */
  value: string;
  fileName: string | null;
  refId: string | null;
  refLabel: string | null;
  deleted: boolean;
  updatedAt: string;
  updatedBy: string;
  versions: MVersion[];
}

export interface MEnv {
  id: string;
  projectId: string;
  name: string;
  color: string;
  protected: boolean;
  folders: Set<string>;
}

export interface MProject {
  id: string;
  name: string;
  /** What people call it; empty shows the name. */
  displayName: string;
  description: string;
  createdAt: string;
}

export interface MChangeset {
  id: string;
  envId: string;
  kind: 'edit' | 'rollback' | 'secret_rollback' | 'rotation';
  at: string;
  by: string;
  rollbackTo: string | null;
  items: { secretId: string; op: Op; version: number; key: string; folder: string }[];
}

export interface MAudit {
  id: string;
  at: string;
  actorType: 'user' | 'machine' | 'system';
  actor: string;
  action: string;
  resourceType: string;
  resource: string;
  result: 'success' | 'denied' | 'failure';
  ip: string | null;
  detail: Record<string, unknown>;
}

export interface MockDB {
  initialized: boolean;
  org: { slug: string; name: string; fileSizeLimit: number | null; expiryReminders: number[] | null };
  /** 全局上限与默认值; null follows the built-in value. */
  /** 开放注册. */
  registration: boolean;
  limits: { fileDefault: number | null; fileMax: number | null; reminders: number[] | null };
  users: MUser[];
  projects: MProject[];
  envs: MEnv[];
  keys: MKey[];
  changesets: MChangeset[];
  audit: MAudit[];
  /** Projects a member can see, with write access or read only. */
  memberAccess: Record<string, 'write' | 'read'>;
}

let seq = 0;
export function newId(): string {
  seq++;
  return `00000000-0000-4000-8000-${seq.toString(16).padStart(12, '0')}`;
}

const DAY = 86_400_000;
const ago = (days: number, hours = 0) => new Date(Date.now() - days * DAY - hours * 3_600_000).toISOString();

export function createDB(initialized = true): MockDB {
  seq = 0;
  const db: MockDB = {
    initialized,
    org: { slug: 'k7m2xq9p', name: 'Acme', fileSizeLimit: null, expiryReminders: null },
    registration: false,
    limits: { fileDefault: null, fileMax: null, reminders: null },
    users: [
      {
        id: newId(),
        username: 'alice',
        displayName: 'Alice Chen',
        email: 'alice@acme.example',
        emailVerified: true,
        password: 'envark-demo',
        totp: false,
        instanceAdmin: true,
        role: 'org_admin',
      },
      {
        id: newId(),
        username: 'bob',
        displayName: 'Bob Li',
        email: 'bob@acme.example',
        emailVerified: true,
        password: 'envark-demo',
        totp: false,
        instanceAdmin: false,
        role: 'member',
      },
      {
        id: newId(),
        username: 'carol',
        displayName: 'Carol Wang',
        email: 'carol@acme.example',
        emailVerified: true,
        password: 'envark-demo',
        totp: true,
        instanceAdmin: false,
        role: 'auditor',
      },
      {
        id: newId(),
        username: 'dave',
        displayName: 'Dave Zhao',
        email: null,
        emailVerified: false,
        password: 'envark-demo',
        totp: false,
        instanceAdmin: false,
        role: 'member',
      },
    ],
    projects: [],
    envs: [],
    keys: [],
    changesets: [],
    audit: [],
    memberAccess: { 'payment-api': 'write', 'web-app': 'write', shared: 'read' },
  };
  if (!initialized) return db;

  const project = (
    [name, displayName]: [string, string],
    description: string,
    envs: [string, string, boolean?][],
    days: number,
  ) => {
    const p: MProject = { id: newId(), name, displayName, description, createdAt: ago(days) };
    db.projects.push(p);
    for (const [envName, color, prot] of envs) {
      db.envs.push({
        id: newId(),
        projectId: p.id,
        name: envName,
        color,
        protected: Boolean(prot),
        folders: new Set(['/']),
      });
    }
    return p;
  };
  const env = (p: MProject, name: string) => {
    const e = db.envs.find((x) => x.projectId === p.id && x.name === name);
    if (!e) throw new Error(`no env ${name}`);
    return e;
  };
  const put = (
    e: MEnv,
    folder: string,
    key: string,
    value: string,
    opts: { by?: string; days?: number; type?: ValueType; ref?: MKey; fileName?: string } = {},
  ) => {
    for (const f of ancestors(folder)) e.folders.add(f);
    const at = ago(opts.days ?? 3, (seq % 7) + 1);
    const by = opts.by ?? 'bob';
    const cs: MChangeset = { id: newId(), envId: e.id, kind: 'edit', at, by, rollbackTo: null, items: [] };
    const ref = opts.ref;
    const refLabel = ref ? labelOf(db, ref) : null;
    const k: MKey = {
      id: newId(),
      envId: e.id,
      folder,
      key,
      version: 1,
      valueType: ref ? 'text' : (opts.type ?? 'text'),
      value: ref ? '' : value,
      fileName: opts.fileName ?? null,
      refId: ref?.id ?? null,
      refLabel,
      deleted: false,
      updatedAt: at,
      updatedBy: by,
      versions: [],
    };
    k.versions.push({
      version: 1,
      op: 'create',
      key,
      valueType: k.valueType,
      value: k.value,
      fileName: k.fileName,
      refId: k.refId,
      refLabel,
      at,
      by,
      changesetId: cs.id,
    });
    cs.items.push({ secretId: k.id, op: 'create', version: 1, key, folder });
    db.changesets.push(cs);
    db.keys.push(k);
    return k;
  };

  const shared = project(
    ['shared', '共享凭据'],
    '多个项目共用的第三方凭据',
    [
      ['dev', 'celadon'],
      ['prod', 'indigo', true],
    ],
    120,
  );
  const openaiDev = put(env(shared, 'dev'), '/ai', 'OPENAI_API_KEY', 'sk-dev-4f9a2c71e0b84d1c', {
    by: 'alice',
    days: 40,
  });
  const openaiProd = put(env(shared, 'prod'), '/ai', 'OPENAI_API_KEY', 'sk-prod-9b3e57a1c2d04e6f', {
    by: 'alice',
    days: 40,
  });
  const sentryProd = put(
    env(shared, 'prod'),
    '/observability',
    'SENTRY_DSN',
    'https://4f1c@o12.ingest.example/77',
    { by: 'alice', days: 30 },
  );
  put(env(shared, 'prod'), '/mail', 'SMTP_PASSWORD', 'mb7-Qx2v-Lp9w', { by: 'alice', days: 18 });

  const pay = project(
    ['payment-api', '支付网关'],
    '支付网关与对账服务',
    [
      ['dev', 'celadon'],
      ['staging', 'gamboge'],
      ['prod', 'indigo', true],
    ],
    90,
  );
  for (const [name, n] of [
    ['dev', 1],
    ['staging', 2],
    ['prod', 3],
  ] as const) {
    const e = env(pay, name);
    put(e, '/', 'APP_ENV', name, { days: 60 });
    put(e, '/', 'LOG_LEVEL', name === 'prod' ? 'info' : 'debug', { days: 50 });
    put(e, '/db', 'DATABASE_URL', `postgres://payment:pw${n}x@db-${name}.internal:5432/payment`, { days: 9 });
    put(e, '/db', 'DATABASE_POOL_SIZE', String(10 * n), { days: 9 });
    put(e, '/cache', 'REDIS_URL', `redis://cache-${name}.internal:6379/0`, { days: 12, by: 'dave' });
    put(e, '/stripe', 'STRIPE_SECRET_KEY', `sk_${name === 'prod' ? 'live' : 'test'}_51Hx${n}Kq8Zr0aBcD`, {
      days: 2,
      by: 'alice',
    });
    put(e, '/stripe', 'STRIPE_WEBHOOK_SECRET', `whsec_${n}Lm3Np5Qr7`, { days: 2, by: 'alice' });
    if (name !== 'dev') {
      put(
        e,
        '/stripe',
        'STRIPE_PRIVATE_KEY',
        '-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----',
        {
          type: 'multiline',
          days: 20,
        },
      );
    }
    put(e, '/ai', 'OPENAI_API_KEY', '', { ref: name === 'prod' ? openaiProd : openaiDev, days: 5 });
  }
  put(env(pay, 'prod'), '/observability', 'SENTRY_DSN', '', { ref: sentryProd, days: 6 });
  put(env(pay, 'prod'), '/certs', 'APPLE_PAY_CERT', btoa('fake-certificate-bytes'), {
    type: 'file',
    fileName: 'apple-pay-merchant.p12',
    days: 30,
    by: 'alice',
  });

  const web = project(
    ['web-app', '官网'],
    '官网与用户中心前端',
    [
      ['dev', 'celadon'],
      ['prod', 'indigo'],
    ],
    80,
  );
  for (const name of ['dev', 'prod']) {
    const e = env(web, name);
    put(e, '/', 'NEXT_PUBLIC_API_URL', `https://api${name === 'dev' ? '-dev' : ''}.acme.example`, {
      days: 14,
    });
    put(e, '/auth', 'SESSION_SECRET', `s3cr3t-${name}-7f2a91`, { days: 25 });
    put(e, '/auth', 'OAUTH_CLIENT_SECRET', `gho_${name}_c41d8f`, { days: 25, by: 'dave' });
    put(e, '/ai', 'OPENAI_API_KEY', '', { ref: name === 'prod' ? openaiProd : openaiDev, days: 4 });
  }

  const data = project(
    ['data-pipeline', '数据管道'],
    '数据同步与离线任务',
    [
      ['dev', 'celadon'],
      ['test', 'clay'],
      ['prod', 'indigo'],
    ],
    60,
  );
  for (const name of ['dev', 'test', 'prod']) {
    const e = env(data, name);
    put(e, '/warehouse', 'WAREHOUSE_DSN', `clickhouse://etl@ch-${name}.internal:9000/dw`, {
      days: 33,
      by: 'dave',
    });
    put(e, '/warehouse', 'WAREHOUSE_PASSWORD', `ch-${name}-pass`, { days: 33, by: 'dave' });
    if (name !== 'test')
      put(e, '/gcp', 'GCP_SERVICE_ACCOUNT', btoa('{"type":"service_account"}'), {
        type: 'file',
        fileName: 'sa.json',
        days: 45,
      });
  }

  const mobile = project(
    ['mobile-app', '移动客户端'],
    'iOS 与 Android 客户端',
    [
      ['dev', 'celadon'],
      ['prod', 'indigo'],
    ],
    45,
  );
  put(env(mobile, 'prod'), '/push', 'APNS_KEY_ID', 'K3Y1D9X2', { days: 70 });
  put(env(mobile, 'prod'), '/push', 'FCM_SERVER_KEY', 'AAAA-fcm-91x', { days: 70 });

  project(['internal-tools', ''], '内部运营后台', [['dev', 'celadon']], 3);

  // A few later edits so that history has more than creations.
  const dbURL = db.keys.find((k) => k.key === 'DATABASE_URL' && env(pay, 'prod').id === k.envId);
  if (dbURL) {
    updateKey(
      db,
      dbURL,
      { value: 'postgres://payment:pw3y@db-prod.internal:5432/payment' },
      'alice',
      ago(1, 3),
    );
  }

  for (const [days, actor, action, resource] of [
    [0, 'alice', 'secret.read', 'payment-api/prod:/stripe/STRIPE_SECRET_KEY'],
    [0, 'alice', 'auth.login', 'alice'],
    [1, 'alice', 'secret.update', 'payment-api/prod:/db/DATABASE_URL'],
    [1, 'bob', 'secret.read', 'payment-api/staging:/db/DATABASE_URL'],
    [2, 'dave', 'auth.login_failed', 'dave'],
    [2, 'alice', 'secret.create', 'payment-api/prod:/stripe/STRIPE_SECRET_KEY'],
    [3, 'alice', 'project.create', 'internal-tools'],
    [5, 'bob', 'environment.rollback', 'payment-api/staging'],
  ] as const) {
    db.audit.push({
      id: newId(),
      at: ago(days, 2),
      actorType: 'user',
      actor,
      action,
      resourceType: action.split('.')[0] ?? '',
      resource,
      result: action === 'auth.login_failed' ? 'failure' : 'success',
      ip: '10.0.3.21',
      detail: action === 'secret.read' ? { purpose: 'show', version: 1 } : {},
    });
  }
  // Instance-level operations, which 实例审计 lists.
  db.audit.push(
    {
      id: newId(),
      at: ago(1, 4),
      actorType: 'system',
      actor: 'system',
      action: 'backup.snapshot',
      resourceType: 'backup',
      resource: 'envark-snapshot-20261210-030000.snap',
      result: 'success',
      ip: null,
      detail: { origin: 'schedule', pushed: ['local'], failed: [] },
    },
    {
      id: newId(),
      at: ago(4, 1),
      actorType: 'user',
      actor: 'alice',
      action: 'mail.update',
      resourceType: 'instance',
      resource: 'mail',
      result: 'success',
      ip: '10.0.3.21',
      detail: { host: 'smtp.example.com' },
    },
  );
  db.audit.sort((a, b) => b.at.localeCompare(a.at));
  return db;
}

export function ancestors(folder: string): string[] {
  const out = ['/'];
  if (folder === '/') return out;
  const parts = folder.split('/').filter(Boolean);
  for (let i = 1; i <= parts.length; i++) out.push(`/${parts.slice(0, i).join('/')}`);
  return out;
}

export function labelOf(db: MockDB, k: MKey): string {
  const e = db.envs.find((x) => x.id === k.envId);
  const p = db.projects.find((x) => x.id === e?.projectId);
  return `${p?.name}.${e?.name}.${k.key}`;
}

/** Records a new version of a key. */
export function updateKey(
  db: MockDB,
  k: MKey,
  next: Partial<Pick<MKey, 'key' | 'value' | 'valueType' | 'fileName' | 'refId' | 'refLabel' | 'deleted'>>,
  by: string,
  at = new Date().toISOString(),
  op: Op = next.deleted ? 'delete' : 'update',
  changeset?: MChangeset,
): MChangeset {
  Object.assign(k, next);
  k.version++;
  k.updatedAt = at;
  k.updatedBy = by;
  const cs = changeset ?? {
    id: newId(),
    envId: k.envId,
    kind: 'edit' as const,
    at,
    by,
    rollbackTo: null,
    items: [],
  };
  if (!changeset) db.changesets.push(cs);
  k.versions.push({
    version: k.version,
    op,
    key: k.key,
    valueType: k.valueType,
    value: k.deleted ? '' : k.value,
    fileName: k.fileName,
    refId: k.refId,
    refLabel: k.refLabel,
    at,
    by,
    changesetId: cs.id,
  });
  cs.items.push({ secretId: k.id, op, version: k.version, key: k.key, folder: k.folder });
  return cs;
}
