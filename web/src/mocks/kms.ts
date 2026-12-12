/**
 * Mock API of KMS keys (internal/kms). Keys belong to projects. The mock has
 * no KMS path policies, so it derives them from project access: admins do
 * everything, members with write access to a project sign, encrypt and
 * manage its keys, members with read access only sign, and auditors see
 * every key through KMS › 签名密钥 without using any.
 */
import { HttpResponse, http } from 'msw';
import type {
  CreateKmsKeyInputBody,
  FieldError,
  KmsKey as Key,
  KmsKeyCan as KeyCan,
  KmsKeyDetail as KeyDetail,
  Problem,
  KmsUsage as Usage,
} from '@/api/gen/types.gen';
import type { MUser } from './db';
import { db, requireRecentAuth } from './handlers';
import { account } from './membersDb';

const ORG = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const HOUR = 3_600_000;

const ALGORITHMS: Record<string, Key['purpose']> = {
  'ecdsa-p256': 'sign',
  'ecdsa-p384': 'sign',
  'rsa-2048': 'sign',
  'rsa-3072': 'sign',
  'rsa-4096': 'sign',
  'aes-256-gcm': 'encrypt',
};

const PUBLIC_KEY = `-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE7Zl1rGdD3p0dP5Qy2f0YH1w7bYQ0
kH0mVb3XoQK3w1yQ4nqv5m0d0b3XlT7xg4r9cA2E7sYp4q6c1o8n8Jz7rA==
-----END PUBLIC KEY-----
`;

type MKey = Omit<KeyDetail, 'can'>;

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const digest = (seed: string) =>
  Array.from(
    { length: 64 },
    (_, i) => '0123456789abcdef'[(seed.charCodeAt(i % seed.length) * (i + 7)) % 16],
  ).join('');

function seed(): MKey[] {
  const signs = (n: number, actor: string, type: Usage['actor_type']): Usage[] =>
    Array.from({ length: n }, (_, i) => ({
      operation: 'sign',
      digest: digest(`${actor}-${i}`),
      actor,
      actor_type: type,
      ip: type === 'machine' ? '10.0.3.21' : '192.168.1.24',
      at: ago((i + 1) * 5 * HOUR),
    }));
  return [
    {
      project: 'payment-api',
      name: 'android-release',
      description: 'Google Play 发版签名',
      purpose: 'sign',
      algorithm: 'rsa-4096',
      protected: true,
      created_by: 'alice',
      created_at: ago(90 * 24 * HOUR),
      last_used_at: ago(5 * HOUR),
      public_key: PUBLIC_KEY,
      usage: signs(6, 'release-ci', 'machine'),
    },
    {
      project: 'payment-api',
      name: 'cosign',
      description: '',
      purpose: 'sign',
      algorithm: 'ecdsa-p256',
      protected: false,
      created_by: 'alice',
      created_at: ago(40 * 24 * HOUR),
      last_used_at: ago(26 * HOUR),
      public_key: PUBLIC_KEY,
      usage: signs(2, 'bob', 'user'),
    },
    {
      project: 'web-app',
      name: 'firmware',
      description: '',
      purpose: 'sign',
      algorithm: 'ecdsa-p384',
      protected: false,
      created_by: 'bob',
      created_at: ago(12 * 24 * HOUR),
      public_key: PUBLIC_KEY,
      usage: [],
    },
    {
      project: 'shared',
      name: 'config-encryption',
      description: '加密下发到边缘节点的配置',
      purpose: 'encrypt',
      algorithm: 'aes-256-gcm',
      protected: false,
      created_by: 'alice',
      created_at: ago(60 * 24 * HOUR),
      last_used_at: ago(3 * HOUR),
      usage: [
        {
          operation: 'decrypt',
          actor: 'edge-node',
          actor_type: 'machine',
          ip: '10.0.8.4',
          at: ago(3 * HOUR),
        },
        { operation: 'encrypt', actor: 'alice', actor_type: 'user', ip: '192.168.1.24', at: ago(30 * HOUR) },
      ],
    },
  ];
}

let keys = seed();

export function resetKMS() {
  keys = seed();
}

/** The keys, for approval protection. */
export function kmsKeys(): MKey[] {
  return keys;
}

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function caller(org: unknown): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return u;
}

/** What the user may do with the keys of a project. */
function canIn(u: MUser, project: string): KeyCan & { see: boolean; create: boolean } {
  if (u.role === 'org_admin') return { see: true, create: true, sign: true, crypt: true, manage: true };
  if (u.role === 'auditor') return { see: true, create: false, sign: false, crypt: false, manage: false };
  const access = db.memberAccess[project];
  if (access === 'write') return { see: true, create: true, sign: true, crypt: true, manage: true };
  if (access === 'read') return { see: true, create: false, sign: true, crypt: false, manage: false };
  return { see: false, create: false, sign: false, crypt: false, manage: false };
}

/** Whether a project has a KMS key of this name. */
export function kmsKeyExists(project: string, name: string): boolean {
  return keys.some((k) => k.project === project && k.name === name);
}

/** The KMS flags of a project for the project list and page. */
export function kmsFlags(u: MUser, project: string) {
  const c = canIn(u, project);
  return { kms: c.see, create_kms_key: c.create };
}

function view(u: MUser, k: MKey): KeyDetail {
  const { see: _, create: __, ...can } = canIn(u, k.project);
  return { ...k, can };
}

function summary(u: MUser, k: MKey): Key {
  const { public_key: _, usage: __, ...rest } = view(u, k);
  return rest;
}

const field = (location: string, code: string): FieldError => ({ location, code });

export const kmsHandlers = [
  http.get(`${ORG}/kms/keys`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    // The query is not exploded: ?project=a,b.
    const projects = new URL(request.url).searchParams
      .getAll('project')
      .flatMap((p) => p.split(','))
      .filter(Boolean);
    const out = keys
      .filter((k) => (projects.length === 0 || projects.includes(k.project)) && canIn(u, k.project).see)
      .sort((a, b) => a.project.localeCompare(b.project) || a.name.localeCompare(b.name))
      .map((k) => summary(u, k));
    return HttpResponse.json({ keys: out });
  }),

  http.post(`${ORG}/projects/:project/kms/keys`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const project = String(params.project);
    if (!db.projects.some((p) => p.name === project)) return problem(404, 'not_found');
    if (!canIn(u, project).create) return problem(403, 'forbidden');
    const body = (await request.json()) as CreateKmsKeyInputBody;
    const name = body.name.trim();
    const fields: FieldError[] = [];
    if (!/^[a-z0-9][a-z0-9-]{0,62}$/.test(name)) fields.push(field('body.name', 'invalid_key_name'));
    const purpose = ALGORITHMS[body.algorithm];
    if (!purpose) fields.push(field('body.algorithm', 'invalid_algorithm'));
    if (fields.length > 0) return problem(422, 'validation_failed', fields);
    if (keys.some((k) => k.project === project && k.name === name))
      return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    const key: MKey = {
      project,
      name,
      description: body.description?.trim() ?? '',
      purpose: purpose ?? 'sign',
      algorithm: body.algorithm as Key['algorithm'],
      protected: false,
      created_by: u.username,
      created_at: new Date().toISOString(),
      public_key: purpose === 'sign' ? PUBLIC_KEY : undefined,
      usage: [],
    };
    keys.push(key);
    return HttpResponse.json(view(u, key), { status: 201 });
  }),

  http.get(`${ORG}/projects/:project/kms/keys/:key`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const k = keys.find((x) => x.project === params.project && x.name === params.key);
    if (!k || !canIn(u, k.project).see) return problem(404, 'not_found');
    return HttpResponse.json(view(u, k));
  }),

  http.delete(`${ORG}/projects/:project/kms/keys/:key`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const k = keys.find((x) => x.project === params.project && x.name === params.key);
    if (!k || !canIn(u, k.project).see) return problem(404, 'not_found');
    if (!canIn(u, k.project).manage) return problem(403, 'forbidden');
    if (k.protected) return problem(409, 'kms_key_protected');
    const stale = requireRecentAuth();
    if (stale) return stale;
    keys = keys.filter((x) => x !== k);
    return new HttpResponse(null, { status: 204 });
  }),
];
