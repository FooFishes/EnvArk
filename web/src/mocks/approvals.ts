/**
 * Mock API of approval requests and approval protection (internal/approvals).
 * Saving to a protected environment, or rolling one back, holds the change as
 * a request; approving a held change applies it as its submitter. Signing
 * requests come from the seed: the console does not sign.
 */
import { HttpResponse, http } from 'msw';
import type {
  ApplyChangesInputBody,
  ApprovalItemView,
  ApprovalProtectionOutputBody,
  ApprovalRef,
  ApprovalRequestDetail,
  ApprovalRequestView,
  ApprovalSummaryOutputBody,
  ApprovalValue,
  FieldError,
  Problem,
  ProtectedEnvironment,
} from '@/api/gen/types.gen';
import type { MEnv, MKey, MUser } from './db';
import { applyChanges, db, findEnv, liveKeys } from './handlers';
import { kmsKeys } from './kms';
import { account, can } from './membersDb';

const ORG = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const REQUESTS = 'approvals.requests';
const PROTECTION = 'approvals.protection';

interface MRequest extends Omit<ApprovalRequestDetail, 'can' | 'item_count'> {
  /** The user who submitted; absent for machines. */
  submitterId?: string;
  /** Values before and after, by item. */
  values: { before?: ApprovalValue; after?: ApprovalValue }[];
  /** The held batch, applied on approval. */
  body?: ApplyChangesInputBody;
  envId?: string;
  /** Keys the request touches, for the 待审批 mark in the editor. */
  secretIds: string[];
}

const at = (ms: number) => new Date(Date.now() + ms).toISOString();
const text = (value: string): ApprovalValue => ({
  value_type: 'text',
  value,
  size: new TextEncoder().encode(value).length,
});
const shownValue = (k: MKey): ApprovalValue =>
  k.refLabel
    ? { value_type: 'text', size: 0, ref_label: k.refLabel }
    : k.valueType === 'file'
      ? { value_type: 'file', size: Math.floor((k.value.length * 3) / 4), file_name: k.fileName ?? undefined }
      : { value_type: k.valueType, value: k.value, size: new TextEncoder().encode(k.value).length };

function seed(): MRequest[] {
  const found = findEnv('payment-api', 'prod');
  const live = found ? liveKeys(found.e.id) : [];
  const target = live[0];
  const bob = db.users.find((u) => u.username === 'bob');
  const base = { project: 'payment-api', note: '', items: [], values: [], secretIds: [] };
  const out: MRequest[] = [
    {
      ...base,
      number: 1,
      kind: 'secret_change',
      status: 'approved',
      environment: 'prod',
      note: '轮换 Stripe 密钥',
      submitter: { type: 'user', name: 'bob' },
      submitterId: bob?.id,
      submitted_at: at(-3 * DAY),
      expires_at: at(4 * DAY),
      decision: { by: 'alice', at: at(-3 * DAY + HOUR), self_approved: false },
      items: [{ position: 0, op: 'update', folder: '/', key: 'STRIPE_SECRET_KEY' }],
      values: [{}],
    },
    {
      ...base,
      number: 2,
      kind: 'kms_sign',
      status: 'rejected',
      kms_key: 'android-release',
      note: 'v3.7.9',
      submitter: { type: 'machine', name: 'release-ci' },
      submitted_at: at(-2 * DAY),
      expires_at: at(-DAY),
      decision: {
        by: 'alice',
        at: at(-2 * DAY + HOUR),
        self_approved: false,
        reason: '版本号不对，重新构建后再提交',
      },
      digest: '9f2c4e1a7b3d5f6e8a0c2b4d6f8e1a3c5b7d9f0e2a4c6b8d0f1e3a5c7b9d2f4e',
      algorithm: 'rsa-4096',
      scheme: 'pkcs1v15',
    },
    {
      ...base,
      number: 4,
      kind: 'kms_sign',
      status: 'pending',
      kms_key: 'android-release',
      note: 'v3.8.0',
      submitter: { type: 'machine', name: 'release-ci' },
      submitted_at: at(-HOUR),
      expires_at: at(23 * HOUR),
      digest: '3b7e9a1c5d2f4e6a8c0b1d3f5e7a9c2b4d6f8e0a1c3e5b7d9f2a4c6e8b0d1f3a',
      algorithm: 'rsa-4096',
      scheme: 'pkcs1v15',
    },
  ];
  if (found && target) {
    out.splice(2, 0, {
      ...base,
      number: 3,
      kind: 'secret_change',
      status: 'pending',
      environment: 'prod',
      note: '接入 Apple Pay',
      submitter: { type: 'user', name: 'bob' },
      submitterId: bob?.id,
      submitted_at: at(-2 * HOUR),
      expires_at: at(7 * DAY - 2 * HOUR),
      envId: found.e.id,
      items: [
        { position: 0, op: 'update', folder: target.folder, key: target.key },
        { position: 1, op: 'create', folder: '/', key: 'APPLE_PAY_MERCHANT_ID' },
      ],
      values: [
        { before: shownValue(target), after: text('rotated-2026-12') },
        { after: text('merchant.com.acme.pay') },
      ],
      secretIds: [target.id],
      body: {
        note: '接入 Apple Pay',
        changes: [
          {
            op: 'update',
            secret_id: target.id,
            expected_version: target.version,
            value_type: 'text',
            value: 'rotated-2026-12',
          },
          {
            op: 'create',
            folder: '/',
            key: 'APPLE_PAY_MERCHANT_ID',
            value_type: 'text',
            value: 'merchant.com.acme.pay',
          },
        ],
      },
    });
  }
  return out;
}

let requests: MRequest[] = [];
let seeded = false;

function all(): MRequest[] {
  if (!seeded) {
    requests = seed();
    seeded = true;
  }
  return requests;
}

export function resetApprovals() {
  seeded = false;
  requests = [];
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

const own = (u: MUser, r: MRequest) => r.submitterId === u.id;

/** Requests past their time are decided as expired before anyone looks. */
function sweep() {
  const now = new Date().toISOString();
  for (const r of all())
    if (r.status === 'pending' && r.expires_at < now) {
      r.status = 'expired';
      r.decision = { by: '', at: r.expires_at, self_approved: false };
    }
}

function listView(r: MRequest): ApprovalRequestView {
  const {
    items,
    values: _,
    body: __,
    envId: ___,
    submitterId: ____,
    secretIds: _____,
    signature: ______,
    ...rest
  } = r;
  return { ...rest, item_count: items.length };
}

function detail(u: MUser, r: MRequest): ApprovalRequestDetail {
  const pending = r.status === 'pending';
  const decide = can(u, REQUESTS, 'edit');
  return {
    ...listView(r),
    items: r.items,
    signature: r.signature,
    can: {
      approve: pending && decide,
      reject: pending && decide,
      withdraw: pending && own(u, r),
      values: r.kind === 'secret_change' || r.kind === 'secret_rollback',
    },
  };
}

function load(u: MUser, number: unknown): MRequest | Response {
  sweep();
  const r = all().find((x) => x.number === Number(number));
  if (!r || (!can(u, REQUESTS, 'view') && !own(u, r))) return problem(404, 'not_found');
  return r;
}

function ref(r: MRequest): ApprovalRef {
  return { number: r.number, status: r.status, expires_at: r.expires_at };
}

function nextNumber() {
  return Math.max(0, ...all().map((r) => r.number)) + 1;
}

/** The request holding keys of an environment, by key id. */
export function pendingRequestOf(secretId: string): number | undefined {
  return all().find((r) => r.status === 'pending' && r.secretIds.includes(secretId))?.number;
}

/** Holds a batch of changes to a protected environment as a request. */
export function holdChanges(u: MUser, projectName: string, e: MEnv, body: ApplyChangesInputBody) {
  const live = liveKeys(e.id);
  const items: ApprovalItemView[] = [];
  const values: MRequest['values'] = [];
  const secretIds: string[] = [];
  for (const c of body.changes) {
    const k = c.secret_id ? live.find((x) => x.id === c.secret_id) : undefined;
    if (c.op !== 'create' && (!k || k.version !== c.expected_version))
      return problem(409, 'conflict', [
        { location: `body.changes[${items.length}].expected_version`, code: 'stale' },
      ]);
    if (k) secretIds.push(k.id);
    const after = c.op === 'delete' ? undefined : c.value !== undefined ? text(c.value) : k && shownValue(k);
    items.push({
      position: items.length,
      op: c.op,
      folder: k?.folder ?? c.folder ?? '/',
      key: k?.key ?? c.key ?? '',
      new_key: k && c.key && c.key !== k.key ? c.key : undefined,
    });
    values.push({ before: k && shownValue(k), after });
  }
  const r: MRequest = {
    number: nextNumber(),
    kind: 'secret_change',
    status: 'pending',
    project: projectName,
    environment: e.name,
    note: body.note ?? '',
    submitter: { type: 'user', name: u.username },
    submitterId: u.id,
    submitted_at: new Date().toISOString(),
    expires_at: at(7 * DAY),
    items,
    values,
    secretIds,
    body,
    envId: e.id,
  };
  all().push(r);
  return HttpResponse.json({ changed: items.length, approval: ref(r) }, { status: 202 });
}

/** Holds a rollback of a protected environment, or of one of its keys. */
export function holdRollback(
  u: MUser,
  projectName: string,
  e: MEnv,
  what: { at?: string; key?: MKey; version?: number; note?: string },
  answer: Record<string, unknown>,
) {
  const r: MRequest = {
    number: nextNumber(),
    kind: what.key ? 'secret_rollback' : 'environment_rollback',
    status: 'pending',
    project: projectName,
    environment: e.name,
    note: what.note ?? '',
    submitter: { type: 'user', name: u.username },
    submitterId: u.id,
    submitted_at: new Date().toISOString(),
    expires_at: at(7 * DAY),
    items: what.key ? [{ position: 0, op: 'rollback', folder: what.key.folder, key: what.key.key }] : [],
    values: what.key ? [{ before: shownValue(what.key) }] : [],
    secretIds: what.key ? [what.key.id] : [],
    rollback_to: what.at,
    version: what.version,
    envId: e.id,
  };
  all().push(r);
  return HttpResponse.json({ ...answer, approval: ref(r) }, { status: 202 });
}

const SIGNATURE =
  'MEUCIQDx3h8p4kV1v2m9QeT3n0yZq7b5w6c8a1s2d3f4g5h6jAIgW7e9r1t3y5u7i9o0p2a4s6d8f0g1h3j5k7l9z1x3c5v7=';

export const approvalHandlers = [
  http.get(`${ORG}/approval-requests`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    sweep();
    const view = new URL(request.url).searchParams.get('view') ?? 'pending';
    if (view !== 'mine' && !can(u, REQUESTS, 'view')) return problem(403, 'forbidden');
    const rows = all()
      .filter((r) =>
        view === 'mine' ? own(u, r) : view === 'pending' ? r.status === 'pending' : r.status !== 'pending',
      )
      .sort((a, b) => b.number - a.number)
      .map(listView);
    return HttpResponse.json({ requests: rows });
  }),

  http.get(`${ORG}/approval-requests-summary`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    sweep();
    const review = can(u, REQUESTS, 'view');
    const body: ApprovalSummaryOutputBody = {
      pending: review ? all().filter((r) => r.status === 'pending').length : 0,
      review,
      decide: can(u, REQUESTS, 'edit'),
      protection: can(u, PROTECTION, 'view'),
      protect: can(u, PROTECTION, 'edit'),
    };
    return HttpResponse.json(body);
  }),

  http.get(`${ORG}/approval-requests/:number`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = load(u, params.number);
    if (r instanceof Response) return r;
    return HttpResponse.json(detail(u, r));
  }),

  http.post(`${ORG}/approval-requests/:number/values`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = load(u, params.number);
    if (r instanceof Response) return r;
    if (r.kind === 'kms_sign' || r.kind === 'environment_rollback') return problem(409, 'kind_unsupported');
    return HttpResponse.json({
      items: r.values.map((v, position) => ({ position, ...v })),
    });
  }),

  http.post(`${ORG}/approval-requests/:number/approve`, async ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, REQUESTS, 'edit')) return problem(403, 'forbidden');
    const r = load(u, params.number);
    if (r instanceof Response) return r;
    if (r.status !== 'pending') return problem(409, 'request_decided');
    const decided = { by: u.username, at: new Date().toISOString(), self_approved: own(u, r) };
    r.status = 'approved';
    if (r.body && r.envId) {
      const submitter = db.users.find((x) => x.id === r.submitterId);
      const e = db.envs.find((x) => x.id === r.envId);
      if (!submitter || !e) {
        r.status = 'failed';
        r.decision = { ...decided, failure: 'submitter_unavailable' };
        return HttpResponse.json(detail(u, r));
      }
      const res = applyChanges(submitter, r.project, e, r.body);
      if (res.status >= 400) {
        const p = (await res.json()) as Problem;
        r.status = 'failed';
        r.decision = { ...decided, failure: p.errors?.[0]?.code || p.code };
        return HttpResponse.json(detail(u, r));
      }
    }
    if (r.kind === 'kms_sign') r.signature = SIGNATURE;
    r.decision = decided;
    return HttpResponse.json(detail(u, r));
  }),

  http.post(`${ORG}/approval-requests/:number/reject`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, REQUESTS, 'edit')) return problem(403, 'forbidden');
    const r = load(u, params.number);
    if (r instanceof Response) return r;
    if (r.status !== 'pending') return problem(409, 'request_decided');
    const { reason = '' } = (await request.json()) as { reason?: string };
    if (!reason.trim())
      return problem(422, 'validation_failed', [{ location: 'body.reason', code: 'reason_required' }]);
    r.status = 'rejected';
    r.decision = {
      by: u.username,
      at: new Date().toISOString(),
      self_approved: own(u, r),
      reason: reason.trim(),
    };
    return HttpResponse.json(detail(u, r));
  }),

  http.post(`${ORG}/approval-requests/:number/withdraw`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const r = load(u, params.number);
    if (r instanceof Response) return r;
    if (!own(u, r)) return problem(403, 'forbidden');
    if (r.status !== 'pending') return problem(409, 'request_decided');
    r.status = 'withdrawn';
    r.decision = { by: u.username, at: new Date().toISOString(), self_approved: false };
    return HttpResponse.json(detail(u, r));
  }),

  http.get(`${ORG}/approval-protection`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, PROTECTION, 'view')) return problem(403, 'forbidden');
    const body: ApprovalProtectionOutputBody = {
      edit: can(u, PROTECTION, 'edit'),
      environments: db.envs.flatMap((e) => {
        const p = db.projects.find((x) => x.id === e.projectId);
        return p
          ? [
              {
                project: p.name,
                environment: e.name,
                color: e.color as ProtectedEnvironment['color'],
                protected: e.protected,
              },
            ]
          : [];
      }),
      kms_keys: kmsKeys()
        .filter((k) => k.purpose === 'sign')
        .map((k) => ({ project: k.project, key: k.name, algorithm: k.algorithm, protected: k.protected })),
    };
    return HttpResponse.json(body);
  }),

  http.put(`${ORG}/approval-protection/environments/:project/:environment`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, PROTECTION, 'edit')) return problem(403, 'forbidden');
    const found = findEnv(String(params.project), String(params.environment));
    if (!found) return problem(404, 'not_found');
    found.e.protected = ((await request.json()) as { protected: boolean }).protected;
    return new HttpResponse(null, { status: 204 });
  }),

  http.put(`${ORG}/approval-protection/kms-keys/:project/:key`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, PROTECTION, 'edit')) return problem(403, 'forbidden');
    const k = kmsKeys().find((x) => x.project === params.project && x.name === params.key);
    if (!k) return problem(404, 'not_found');
    if (k.purpose !== 'sign') return problem(409, 'not_signing_key');
    k.protected = ((await request.json()) as { protected: boolean }).protected;
    return new HttpResponse(null, { status: 204 });
  }),
];
