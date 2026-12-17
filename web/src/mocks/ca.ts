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
  CreateTemplateInputBody,
  FieldError,
  IssuedCertificate,
  Problem,
  RevokeCaInputBody,
  RevokedEntry,
  RevokeIssuedInputBody,
  Template,
  UpdateTemplateInputBody,
} from '@/api/gen/types.gen';
import { dn, hex } from './certsDb';
import type { MUser } from './db';
import { db, requireRecentAuth } from './handlers';
import { account, can } from './membersDb';
import { staleAnswer, versionOf } from './version';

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

/** Issuing templates, with the CA each belongs to. */
let templates: Template[] = [];

/** What a template allows, as forms send it. */
type TemplateFields = Omit<UpdateTemplateInputBody, 'version'>;

/** Like the server: the version covers what a template allows. */
const templateVersion = (t: Omit<Template, 'version'>) =>
  versionOf(t.description, t.domains, t.ip_ranges, t.usage, t.max_days);
const withVersion = (t: Omit<Template, 'version'>): Template => ({ ...t, version: templateVersion(t) });
/** Issued certificates, by CA name, newest first. */
let issued: Record<string, IssuedCertificate[]> = {};

function seedTemplates() {
  const day = (n: number) => iso(Date.now() - n * DAY);
  const seed: Omit<Template, 'version'>[] = [
    {
      name: 'mtls',
      project: 'payment-api',
      ca: 'services',
      description: '支付服务之间的 mTLS',
      domains: ['*.svc.internal'],
      ip_ranges: ['10.0.0.0/16'],
      usage: 'both',
      max_days: 90,
      created_by: 'alice',
      updated_at: day(40),
      can_issue: true,
    },
    {
      name: 'local-https',
      project: 'web-app',
      ca: 'dev-https',
      description: '',
      domains: ['*.dev.internal', 'localhost'],
      ip_ranges: ['127.0.0.1/32'],
      usage: 'server',
      max_days: 30,
      created_by: 'alice',
      updated_at: day(20),
      can_issue: true,
    },
  ];
  templates = seed.map(withVersion);
  issued = {
    services: [
      {
        serial: '5f1a90c2d77e41b8a3c6e2f0b9d41a7c',
        common_name: 'orders.svc.internal',
        dns: ['orders.svc.internal'],
        ips: ['10.0.3.4'],
        template: 'mtls',
        project: 'payment-api',
        not_before: day(10),
        not_after: iso(Date.now() + 80 * DAY),
        key_source: 'csr',
        issued_by: 'payments-ci',
        issued_by_type: 'machine',
        issued_at: day(10),
      },
      {
        serial: '3b07c1e9a2f54d6c8e1b0a9f7d3c2e15',
        common_name: 'billing.svc.internal',
        dns: ['billing.svc.internal'],
        ips: [],
        template: 'mtls',
        project: 'payment-api',
        not_before: day(30),
        not_after: iso(Date.now() + 60 * DAY),
        key_source: 'server',
        issued_by: 'bob',
        issued_by_type: 'user',
        issued_at: day(30),
      },
    ],
  };
}
seedTemplates();

export function resetCA() {
  cas = seed();
  revocations = {};
  seedTemplates();
}

/** Whether the project has an issuing template of this name. */
export function templateExists(project: string, name: string) {
  return templates.some((t) => t.project === project && t.name === name);
}

const DOMAIN = /^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/;
const RANGE = /^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/;

/** Checks and normalizes what a template allows, as the server does. */
function cleanTemplate(b: TemplateFields): { fields: FieldError[]; out: TemplateFields } {
  const fields: FieldError[] = [];
  const domains = (b.domains ?? []).map((d) => d.trim().toLowerCase());
  domains.forEach((d, i) => {
    if (!DOMAIN.test(d) || d === '*') fields.push({ location: `body.domains[${i}]`, code: 'invalid_domain' });
  });
  const ranges = (b.ip_ranges ?? []).map((r) => r.trim()).map((r) => (r.includes('/') ? r : `${r}/32`));
  ranges.forEach((r, i) => {
    if (!RANGE.test(r)) fields.push({ location: `body.ip_ranges[${i}]`, code: 'invalid_ip_range' });
  });
  if (!domains.length && !ranges.length)
    fields.push({ location: 'body.domains', code: 'template_without_names' });
  if (!(b.max_days >= 1 && b.max_days <= 3650))
    fields.push({ location: 'body.max_days', code: 'invalid_validity' });
  return {
    fields,
    out: {
      ...b,
      description: b.description?.trim() ?? '',
      domains: [...new Set(domains)],
      ip_ranges: [...new Set(ranges)],
    },
  };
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
    templates: templates.filter((t) => t.ca === c.name),
    issued: issued[c.name] ?? [],
    issued_total: (issued[c.name] ?? []).length,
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
    return HttpResponse.json({
      cas: sorted.map(listed),
      templates: templates
        .map((t) => ({ name: t.name, project: t.project, ca: t.ca }))
        .sort((a, b) => a.project.localeCompare(b.project) || a.name.localeCompare(b.name)),
      manage: can(u, ITEM, 'edit'),
    });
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

  // Every member finds the CAs to download, by name and kind only.
  http.get(`${ORG}/ca-certificates`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    const shown = cas.filter((c) => !c.revoked_at).sort((a, b) => a.name.localeCompare(b.name));
    return HttpResponse.json({ cas: shown.map((c) => ({ name: c.name, kind: c.kind })) });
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

  http.post(`${ORG}/cas/:ca/templates`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    if (c.kind !== 'intermediate') return problem(409, 'ca_not_intermediate');
    if (c.revoked_at) return problem(409, 'ca_unusable');
    const b = (await request.json()) as CreateTemplateInputBody;
    const { fields, out } = cleanTemplate(b);
    if (!NAME.test(b.name?.trim() ?? '')) fields.push({ location: 'body.name', code: 'invalid_ca_name' });
    if (!db.projects.some((p) => p.name === b.project))
      fields.push({ location: 'body.project', code: 'not_found' });
    if (fields.length) return problem(422, 'validation_failed', fields);
    if (templateExists(b.project, b.name.trim()))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    const t: Template = withVersion({
      name: b.name.trim(),
      project: b.project,
      ca: c.name,
      description: out.description ?? '',
      domains: out.domains ?? [],
      ip_ranges: out.ip_ranges ?? [],
      usage: out.usage,
      max_days: out.max_days,
      created_by: u.username,
      updated_at: new Date().toISOString(),
      can_issue: true,
    });
    templates.push(t);
    return HttpResponse.json(t, { status: 201 });
  }),

  http.get(`${ORG}/projects/:project/cert-templates`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    return HttpResponse.json({ templates: templates.filter((t) => t.project === params.project) });
  }),

  http.put(`${ORG}/projects/:project/cert-templates/:template`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const t = templates.find((x) => x.project === params.project && x.name === params.template);
    if (!t) return problem(404, 'not_found');
    const sent = (await request.json()) as UpdateTemplateInputBody;
    const refused = staleAnswer(sent.version, t.version);
    if (refused) return refused;
    const { fields, out } = cleanTemplate(sent);
    if (fields.length) return problem(422, 'validation_failed', fields);
    Object.assign(
      t,
      withVersion({
        ...t,
        description: out.description ?? '',
        domains: out.domains ?? [],
        ip_ranges: out.ip_ranges ?? [],
        usage: out.usage,
        max_days: out.max_days,
        updated_at: new Date().toISOString(),
      }),
    );
    return HttpResponse.json(t);
  }),

  http.delete(`${ORG}/projects/:project/cert-templates/:template`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const t = templates.find((x) => x.project === params.project && x.name === params.template);
    if (!t) return problem(404, 'not_found');
    templates = templates.filter((x) => x !== t);
    return new HttpResponse(null, { status: 204 });
  }),

  http.post(`${ORG}/cas/:ca/certificates/:serial/revoke`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    const cert = c && issued[c.name]?.find((x) => x.serial === params.serial);
    if (!c || !cert) return problem(404, 'not_found');
    if (cert.revoked_at) return problem(409, 'certificate_revoked');
    const stale = requireRecentAuth();
    if (stale) return stale;
    const { reason = 'unspecified' } = (await request.json()) as RevokeIssuedInputBody;
    const at = new Date().toISOString();
    Object.assign(cert, { revoked_at: at, revocation_reason: reason, revoked_by: u.username });
    revocations[c.id] = [
      {
        kind: 'certificate',
        name: cert.common_name,
        subject: `CN=${cert.common_name}`,
        serial: cert.serial,
        reason,
        revoked_at: at,
        revoked_by: u.username,
      },
      ...(revocations[c.id] ?? []),
    ];
    return HttpResponse.json(cert);
  }),

  http.delete(`${ORG}/cas/:ca`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!can(u, ITEM, 'edit')) return problem(403, 'forbidden');
    const c = cas.find((x) => x.name === params.ca);
    if (!c) return problem(404, 'not_found');
    if (cas.some((x) => x.parent === c.name)) return problem(409, 'ca_has_children');
    if (templates.some((t) => t.ca === c.name)) return problem(409, 'ca_has_templates');
    const stale = requireRecentAuth();
    if (stale) return stale;
    cas = cas.filter((x) => x !== c);
    return new HttpResponse(null, { status: 204 });
  }),
];
