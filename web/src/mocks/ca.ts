/**
 * Mock API of private CAs (internal/ca). Holders of 私有 CA 与签发模板 list
 * and show CAs; edit creates and deletes them. CA certificates are public to
 * the organization.
 */
import { HttpResponse, http } from 'msw';
import type {
  Ca,
  CaDetailOutputBody,
  CaRevocation,
  CertInfo,
  CreateCaInputBody,
  FieldError,
  Problem,
  RevokeCaInputBody,
  RevokedEntry,
} from '@/api/gen/types.gen';
import { dn, hex } from './certsDb';
import type { MUser } from './db';
import { db, requireRecentAuth } from './handlers';
import { account, can } from './membersDb';

const ORG = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const ITEM = 'certificates.private_ca';
const DAY = 86_400_000;
const NAME = /^[a-z0-9][a-z0-9-]{0,62}$/;
const ALGORITHMS = ['ecdsa-p256', 'ecdsa-p384', 'rsa-2048', 'rsa-3072', 'rsa-4096'];
const KEY_NAMES: Record<string, string> = {
  'ecdsa-p256': 'ECDSA P-256',
  'ecdsa-p384': 'ECDSA P-384',
  'rsa-2048': 'RSA 2048',
  'rsa-3072': 'RSA 3072',
  'rsa-4096': 'RSA 4096',
};

interface MCA extends Ca {
  id: string;
  commonName: string;
  organization: string;
  revocation?: CaRevocation;
}

/** What each CA revoked, by issuer id. */
let revocations: Record<string, RevokedEntry[]> = {};

const iso = (ms: number) => new Date(ms).toISOString();

function make(
  name: string,
  cn: string,
  org: string,
  algorithm: string,
  parent: MCA | undefined,
  days: number,
  ageDays: number,
  description = '',
): MCA {
  const start = Date.now() - ageDays * DAY;
  return {
    id: crypto.randomUUID(),
    name,
    description,
    kind: parent ? 'intermediate' : 'root',
    parent: parent?.name,
    algorithm,
    subject: dn(cn, org || undefined).text,
    serial: hex(16, name),
    not_before: iso(start),
    not_after: iso(start + days * DAY),
    created_by: 'alice',
    created_at: iso(start),
    commonName: cn,
    organization: org,
  };
}

function seed(): MCA[] {
  const root = make(
    'acme-root',
    'Acme Internal Root CA',
    'Acme',
    'ecdsa-p384',
    undefined,
    3650,
    200,
    '内部服务与开发环境的信任根',
  );
  return [
    root,
    make('services', 'Acme Services CA', 'Acme', 'ecdsa-p256', root, 1825, 200, '内部服务 mTLS'),
    make('dev-https', 'Acme Dev HTTPS CA', 'Acme', 'ecdsa-p256', root, 730, 30, '局域网开发 HTTPS'),
  ];
}

let cas = seed();

export function resetCA() {
  cas = seed();
  revocations = {};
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

function listed(c: MCA): Ca {
  const { id: _, commonName: __, organization: ___, revocation: ____, ...rest } = c;
  return rest;
}

function info(c: MCA): CertInfo {
  const parent = cas.find((x) => x.name === c.parent);
  const subject = dn(c.commonName, c.organization || undefined);
  return {
    version: 3,
    subject,
    issuer: parent ? dn(parent.commonName, parent.organization || undefined) : subject,
    serial: c.serial,
    not_before: c.not_before,
    not_after: c.not_after,
    san: { dns: [], ip: [], email: [], uri: [] },
    public_key: KEY_NAMES[c.algorithm] ?? c.algorithm,
    signature_algorithm: parent?.algorithm.startsWith('rsa') ? 'SHA256-RSA' : 'ECDSA-SHA384',
    key_usage: ['digital_signature', 'cert_sign', 'crl_sign'],
    ext_key_usage: [],
    basic_constraints: { present: true, is_ca: true },
    sha1: hex(20, `${c.name}1`),
    sha256: hex(32, `${c.name}256`),
    ocsp: [],
    crl: [],
    issuing_certificate_urls: [],
    self_signed: !parent,
    extensions: [],
  };
}

function detail(u: MUser, c: MCA): CaDetailOutputBody {
  const chain = [c.name];
  for (let p = cas.find((x) => x.name === c.parent); p; p = cas.find((x) => x.name === p?.parent))
    chain.push(p.name);
  return {
    ...listed(c),
    chain,
    children: cas
      .filter((x) => x.parent === c.name)
      .map((x) => x.name)
      .sort(),
    certificate: info(c),
    manage: can(u, ITEM, 'edit'),
    revocation: c.revocation,
    revoked: revocations[c.id] ?? [],
    crl_path: `/crl/${c.id}`,
  };
}

const PEM = (name: string) =>
  `-----BEGIN CERTIFICATE-----\nMIIBmock${name.replace(/-/g, '')}AwIBAgIQ\n-----END CERTIFICATE-----\n`;

export const caHandlers = [
  http.get(`${ORG}/cas`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'view')) return problem(403, 'forbidden');
    const sorted = [...cas].sort((a, b) => a.name.localeCompare(b.name));
    return HttpResponse.json({ cas: sorted.map(listed), manage: can(u, ITEM, 'edit') });
  }),

  http.post(`${ORG}/cas`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const b = (await request.json()) as CreateCaInputBody;
    const name = b.name.trim();
    const fields: FieldError[] = [];
    if (!NAME.test(name)) fields.push({ location: 'body.name', code: 'invalid_ca_name' });
    if (!b.common_name.trim()) fields.push({ location: 'body.common_name', code: 'required' });
    const algorithm = b.algorithm || 'ecdsa-p256';
    if (!ALGORITHMS.includes(algorithm))
      fields.push({ location: 'body.algorithm', code: 'invalid_algorithm' });
    const parent = b.parent ? cas.find((x) => x.name === b.parent) : undefined;
    if (b.parent && !parent) fields.push({ location: 'body.parent', code: 'ca_not_found' });
    if (parent?.revoked_at) fields.push({ location: 'body.parent', code: 'parent_revoked' });
    const days = b.validity_days || (parent ? 1825 : 3650);
    if (days < 1 || days > 7300) fields.push({ location: 'body.validity_days', code: 'invalid_validity' });
    else if (parent && Date.now() + days * DAY > Date.parse(parent.not_after))
      fields.push({ location: 'body.validity_days', code: 'validity_exceeds_parent' });
    if (fields.length) return problem(422, 'validation_failed', fields);
    if (cas.some((x) => x.name === name))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    const c = make(
      name,
      b.common_name.trim(),
      b.organization?.trim() ?? '',
      algorithm,
      parent,
      days,
      0,
      b.description?.trim(),
    );
    c.created_by = u.username;
    cas.push(c);
    return HttpResponse.json(detail(u, c), { status: 201 });
  }),

  http.get(`${ORG}/cas/:ca`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'view')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    return HttpResponse.json(detail(u, c));
  }),

  http.get(`${ORG}/cas/:ca/certificate`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    const chain = new URL(request.url).searchParams.get('chain') === 'true' && c.parent;
    const names = [c.name];
    if (chain)
      for (let p = cas.find((x) => x.name === c.parent); p; p = cas.find((x) => x.name === p?.parent))
        names.push(p.name);
    return HttpResponse.json({
      pem: names.map(PEM).join(''),
      file_name: chain ? `${c.name}-chain.crt` : `${c.name}.crt`,
    });
  }),

  http.post(`${ORG}/cas/:ca/revoke`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    const parent = cas.find((x) => x.name === c.parent);
    if (!parent) return problem(409, 'root_not_revocable');
    if (c.revoked_at) return problem(409, 'ca_revoked');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const { reason = 'unspecified' } = (await request.json()) as RevokeCaInputBody;
    const at = new Date().toISOString();
    c.revoked_at = at;
    c.revocation = { reason, revoked_at: at, revoked_by: u.username };
    revocations[parent.id] = [
      {
        kind: 'ca',
        name: c.name,
        subject: c.subject,
        serial: c.serial,
        reason,
        revoked_at: at,
        revoked_by: u.username,
      },
      ...(revocations[parent.id] ?? []),
    ];
    return HttpResponse.json(detail(u, c));
  }),

  http.get('/api/v1/crl/:id', ({ params }) => {
    if (!cas.some((x) => x.id === params.id)) return problem(404, 'not_found');
    return new HttpResponse(new Uint8Array([0x30, 0x00]), {
      headers: { 'Content-Type': 'application/pkix-crl' },
    });
  }),

  http.delete(`${ORG}/cas/:ca`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    if (cas.some((x) => x.parent === c.name)) return problem(409, 'ca_has_children');
    const stale = requireRecentAuth();
    if (stale) return stale;
    cas = cas.filter((x) => x !== c);
    return new HttpResponse(null, { status: 204 });
  }),
];
