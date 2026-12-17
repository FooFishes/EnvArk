/**
 * Mock API of 证书 and of the notifications around it: hosted certificates,
 * the expiry webhook test and the instance's SMTP server. Follows the
 * server's rules (internal/pki, internal/notify) and error codes. Uploads are
 * not parsed: the file name and content stand in for what the server reads.
 *
 * - `.p12`, `.pfx`, `.jks`, `.keystore`: need a password; `wrong` is incorrect.
 * - `.p8`, `.key`: a private key without certificate.
 * - Content containing `garbage`: unreadable. `PRIVATE KEY`: holds a key.
 *   Two `BEGIN CERTIFICATE` blocks: a complete chain. `expired`: expired.
 */
import { HttpResponse, http } from 'msw';
import type {
  CertDetailOutputBody,
  CertInspection,
  CertListOutputBody,
  CertReminder,
  CertSummary,
  CertUploadBody,
  CertVersion,
  CreateCertInputBody,
  ExportCertInputBody,
  ExportCertOutputBody,
  FieldError,
  MailSettings,
  MailSettingsBody,
  Problem,
  UpdateMailSettingsData,
  WebhookInput,
  WebhookListSetting,
} from '@/api/gen/types.gen';
import {
  certsState,
  DAY,
  daysLeft,
  fakeDetails,
  keyOnlyDetails,
  type MCert,
  type MCertVersion,
  type MMail,
  reminderPoints,
  resetCerts,
  statusOf,
} from './certsDb';
import { type MUser, newId } from './db';
import { db } from './handlers';
import { account, can } from './membersDb';
import { staleAnswer, versionOf } from './version';

export { resetCerts };

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';
const MAX_FILE = 1 << 20;
const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const invalid = (location: string, code: string, message?: string) =>
  problem(422, 'validation_failed', [{ location, code, message }]);
const noContent = () => new HttpResponse(null, { status: 204 });

function caller(org?: unknown): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== undefined && org !== db.org.slug) return problem(404, 'not_found');
  return u;
}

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

// Reading -----------------------------------------------------------------------

const currentOf = (c: MCert) => c.versions.find((v) => v.version === c.current) as MCertVersion;
const leafOf = (v: MCertVersion) => v.details.certificates[0];

function versionView(v: MCertVersion): CertVersion {
  const l = leafOf(v);
  return {
    version: v.version,
    source_format: v.sourceFormat,
    file_name: v.fileName,
    size: v.size,
    subject: l?.subject.text ?? '',
    not_before: l?.not_before,
    not_after: l?.not_after,
    status: statusOf(l?.not_after),
    days_left: l ? daysLeft(l.not_after) : 0,
    has_private_key: v.hasKey,
    chain_complete: l ? v.details.chain_complete : undefined,
    uploaded_by: v.uploadedBy,
    uploaded_at: v.uploadedAt,
  };
}

function summary(c: MCert, u: MUser): CertSummary {
  const v = versionView(currentOf(c));
  return {
    id: c.id,
    project: c.project,
    name: c.name,
    category: c.category,
    subject: v.subject,
    not_after: v.not_after,
    status: v.status,
    days_left: v.days_left,
    has_private_key: v.has_private_key,
    chain_complete: v.chain_complete,
    source_format: v.source_format,
    version: c.current,
    updated_at: c.updatedAt,
    can: certCan(u),
  };
}

/** Points already reached count as sent at the moment they were reached. */
function reminders(v: MCertVersion): CertReminder[] {
  const notAfter = leafOf(v)?.not_after;
  if (!notAfter) return [];
  const end = Date.parse(notAfter);
  const now = Date.now();
  const uploaded = Date.parse(v.uploadedAt);
  return [...reminderPoints()]
    .sort((a, b) => b - a)
    .map((days): CertReminder => {
      const due = end - days * DAY;
      const r: CertReminder = {
        days,
        due_at: new Date(due).toISOString(),
        state: 'scheduled',
        deliveries: [],
      };
      if (due > now) return r;
      if (due < uploaded) return { ...r, state: 'skipped' };
      return {
        ...r,
        state: 'sent',
        sent_at: new Date(due).toISOString(),
        deliveries: [
          { channel: 'console', sent: 1, pending: 0, failed: 0 },
          ...(certsState().webhooks.length
            ? [{ channel: 'webhook' as const, sent: certsState().webhooks.length, pending: 0, failed: 0 }]
            : []),
          ...(certsState().mail ? [{ channel: 'email' as const, sent: 2, pending: 0, failed: 0 }] : []),
        ],
      };
    });
}

function detail(c: MCert, u: MUser): CertDetailOutputBody {
  const cur = currentOf(c);
  return {
    certificate: summary(c, u),
    current: versionView(cur),
    details: cur.details,
    versions: [...c.versions].reverse().map(versionView),
    reminders: reminders(cur),
    formats: cur.details.certificates.length ? ['pem', 'pkcs12', 'jks', 'base64'] : ['pem', 'base64'],
  };
}

const findCert = (project: unknown, name: unknown) =>
  certsState().certs.find((c) => c.project === project && c.name === name);

/**
 * What a user may do with certificates. The mock grants through 证书托管
 * only: view shows every project's certificates, edit adds the private key
 * and managing.
 */
const certCan = (u: MUser) => ({
  private_key: can(u, 'certificates.hosted', 'edit'),
  manage: can(u, 'certificates.hosted', 'edit'),
});

/** The certificate flags of a project for the project list. */
export function certFlags(u: MUser, project: string) {
  void project;
  return {
    certificates: can(u, 'certificates.hosted', 'view'),
    upload_certificate: can(u, 'certificates.hosted', 'edit'),
  };
}

const projectExists = (name: unknown) => db.projects.some((p) => p.name === name);

// Uploads -----------------------------------------------------------------------

interface Parsed {
  sourceFormat: MCertVersion['sourceFormat'];
  details: MCertVersion['details'];
  size: number;
  fileName: string;
}

function decode(b64: string | undefined): string {
  if (!b64) return '';
  try {
    return atob(b64);
  } catch {
    return '\0';
  }
}

const ext = (name: string) => name.toLowerCase().match(/\.[a-z0-9]+$/)?.[0] ?? '';

/** Reads an upload like the server would, from its name and content. */
function parseUpload(b: CertUploadBody): Parsed | Response {
  const text = decode(b.file);
  const fileName = (b.file_name ?? '').split(/[\\/]/).pop() || 'certificate';
  if (text.length > MAX_FILE) return invalid('body.file', 'file_too_large');
  if (b.key_file && decode(b.key_file).length > MAX_FILE) return invalid('body.key_file', 'file_too_large');
  if (!text.trim()) return invalid('body.file', 'cert_empty');
  if (text.includes('garbage')) return invalid('body.file', 'cert_unreadable');
  const e = ext(fileName);
  const store = ['.p12', '.pfx', '.jks', '.keystore'].includes(e);
  if (store && !b.password) return invalid('body.password', 'cert_password_required');
  if (store && b.password === 'wrong') return invalid('body.password', 'cert_password_incorrect');
  if (['.csr', '.p7b', '.p7c'].includes(e)) return invalid('body.file', 'cert_unsupported');

  if (e === '.p8' || e === '.key') {
    return { sourceFormat: 'pkcs8', details: keyOnlyDetails(), size: text.length, fileName };
  }
  const hasKey = store || text.includes('PRIVATE KEY');
  if (hasKey && b.key_file) return invalid('body.key_file', 'cert_key_present');
  const keyText = decode(b.key_file);
  if (b.key_file && keyText.includes('garbage')) return invalid('body.key_file', 'cert_unreadable');
  if (b.key_file && keyText.includes('mismatch')) return invalid('body.key_file', 'cert_key_mismatch');

  const now = Date.now();
  const base = fileName.replace(/\.[^.]+$/, '');
  const cn = base.includes('.') ? base : base.replace(/-/g, '.');
  const expired = text.includes('expired');
  const notAfter = expired ? now - 3 * DAY : now + 730 * DAY - 3_600_000;
  const complete = store || (text.match(/BEGIN CERTIFICATE/g)?.length ?? 0) >= 2;
  const sourceFormat: Parsed['sourceFormat'] =
    e === '.jks' || e === '.keystore'
      ? 'jks'
      : store
        ? 'pkcs12'
        : e === '.der' || (e === '.cer' && !text.includes('-----BEGIN'))
          ? 'der'
          : 'pem';
  return {
    sourceFormat,
    fileName,
    size: text.length,
    details: fakeDetails({
      cn,
      dns: [cn],
      notBefore: notAfter - 760 * DAY,
      notAfter,
      chainComplete: complete,
      key: hasKey || b.key_file ? 'ECDSA P-256' : undefined,
      alias: sourceFormat === 'jks' ? base : undefined,
    }),
  };
}

function suggest(fileName: string, p: Parsed): CertSummary['category'] {
  const n = fileName.toLowerCase();
  if (!p.details.certificates.length || p.sourceFormat === 'jks' || /apns|apple|iphone/.test(n))
    return 'mobile';
  if (/pay|wechat|tenpay|alipay|unionpay|apiclient/.test(n)) return 'payment';
  if (/client|mtls/.test(n)) return 'client';
  return 'web';
}

function newVersion(n: number, p: Parsed, by: string): MCertVersion {
  return {
    version: n,
    sourceFormat: p.sourceFormat,
    fileName: p.fileName,
    size: p.size,
    details: p.details,
    hasKey: Boolean(p.details.private_key),
    uploadedBy: by,
    uploadedAt: new Date().toISOString(),
  };
}

// Handlers ----------------------------------------------------------------------

export const certsHandlers = [
  http.get(`${API}/orgs/:org/certs`, ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    // The query is not exploded: ?project=a,b.
    const projects = new URL(request.url).searchParams
      .getAll('project')
      .flatMap((p) => p.split(','))
      .filter(Boolean);
    const sees = can(u, 'certificates.hosted', 'view');
    // Like the server: nearest expiry first, uploads without expiry last.
    const expiry = (s: CertSummary) => (s.not_after ? Date.parse(s.not_after) : Number.POSITIVE_INFINITY);
    return HttpResponse.json<CertListOutputBody>({
      certificates: certsState()
        .certs.filter((c) => sees && (projects.length === 0 || projects.includes(c.project)))
        .map((c) => summary(c, u))
        .sort(
          (a, b) =>
            expiry(a) - expiry(b) || a.project.localeCompare(b.project) || a.name.localeCompare(b.name),
        ),
      reminder_days: [...reminderPoints()].sort((a, b) => b - a),
    });
  }),

  http.post(`${API}/orgs/:org/projects/:project/inspect-certificate`, async ({ params, request }) => {
    const u = allow(params.org, 'certificates.hosted', 'edit');
    if (u instanceof Response) return u;
    if (!projectExists(params.project)) return problem(404, 'not_found');
    const b = (await request.json()) as CertUploadBody;
    const p = parseUpload(b);
    if (p instanceof Response) return p;
    const notAfter = p.details.certificates[0]?.not_after;
    return HttpResponse.json<CertInspection>({
      source_format: p.sourceFormat,
      suggested_category: suggest(p.fileName, p),
      details: p.details,
      not_after: notAfter,
      status: statusOf(notAfter),
      days_left: notAfter ? daysLeft(notAfter) : 0,
    });
  }),

  http.post(`${API}/orgs/:org/projects/:project/certs`, async ({ params, request }) => {
    const u = allow(params.org, 'certificates.hosted', 'edit');
    if (u instanceof Response) return u;
    if (!projectExists(params.project)) return problem(404, 'not_found');
    const project = String(params.project);
    const b = (await request.json()) as CreateCertInputBody;
    if (!namePattern.test(b.name)) return invalid('body.name', 'invalid_name');
    const p = parseUpload(b);
    if (p instanceof Response) return p;
    if (findCert(project, b.name))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    const now = new Date().toISOString();
    const c: MCert = {
      id: newId(),
      project,
      name: b.name,
      category: b.category,
      current: 1,
      versions: [newVersion(1, p, u.username)],
      createdAt: now,
      updatedAt: now,
    };
    certsState().certs.push(c);
    record(u.username, 'cert.create', 'certificate', `${c.project}/${c.name}`, {
      category: c.category,
      format: p.sourceFormat,
      private_key: Boolean(p.details.private_key),
    });
    return HttpResponse.json<CertDetailOutputBody>(detail(c, u), { status: 201 });
  }),

  http.get(`${API}/orgs/:org/projects/:project/certs/:cert`, ({ params }) => {
    const u = allow(params.org, 'certificates.hosted', 'view');
    if (u instanceof Response) return u;
    const c = findCert(params.project, params.cert);
    if (!c) return problem(404, 'not_found');
    return HttpResponse.json<CertDetailOutputBody>(detail(c, u));
  }),

  http.post(`${API}/orgs/:org/projects/:project/certs/:cert/versions`, async ({ params, request }) => {
    const u = allow(params.org, 'certificates.hosted', 'edit');
    if (u instanceof Response) return u;
    const c = findCert(params.project, params.cert);
    if (!c) return problem(404, 'not_found');
    const p = parseUpload((await request.json()) as CertUploadBody);
    if (p instanceof Response) return p;
    const n = Math.max(...c.versions.map((v) => v.version)) + 1;
    c.versions.push(newVersion(n, p, u.username));
    c.current = n;
    c.updatedAt = new Date().toISOString();
    record(u.username, 'cert.version', 'certificate', `${c.project}/${c.name}`, {
      version: n,
      format: p.sourceFormat,
      private_key: Boolean(p.details.private_key),
    });
    return HttpResponse.json<CertDetailOutputBody>(detail(c, u), { status: 201 });
  }),

  http.delete(`${API}/orgs/:org/projects/:project/certs/:cert`, ({ params }) => {
    const u = allow(params.org, 'certificates.hosted', 'edit');
    if (u instanceof Response) return u;
    const c = findCert(params.project, params.cert);
    if (!c) return problem(404, 'not_found');
    certsState().certs = certsState().certs.filter((x) => x !== c);
    record(u.username, 'cert.delete', 'certificate', `${c.project}/${c.name}`, {
      versions: c.versions.length,
    });
    return noContent();
  }),

  http.post(`${API}/orgs/:org/projects/:project/certs/:cert/export`, async ({ params, request }) => {
    const u = allow(params.org, 'certificates.hosted', 'view');
    if (u instanceof Response) return u;
    const c = findCert(params.project, params.cert);
    if (!c) return problem(404, 'not_found');
    const b = (await request.json()) as ExportCertInputBody;
    const v = b.version ? c.versions.find((x) => x.version === b.version) : currentOf(c);
    if (!v) return problem(404, 'not_found');
    const hasCerts = v.details.certificates.length > 0;
    if (!hasCerts && (b.format === 'pkcs12' || b.format === 'jks'))
      return invalid('body.format', 'format_unavailable');
    if (b.format === 'pkcs12' || b.format === 'jks') {
      if (!b.password) return invalid('body.password', 'export_password_required');
      if (b.password.length < 6) return invalid('body.password', 'export_password_too_short');
    }
    const withKey = v.hasKey && can(u, 'certificates.hosted', 'edit');
    if (!hasCerts && !withKey) return problem(403, 'forbidden');
    const pem = [
      ...v.details.certificates.map(
        (x) => `-----BEGIN CERTIFICATE-----\n${btoa(x.subject.text)}\n-----END CERTIFICATE-----\n`,
      ),
      withKey ? '-----BEGIN PRIVATE KEY-----\nTU9DSw==\n-----END PRIVATE KEY-----\n' : '',
    ].join('');
    const content = b.format === 'base64' ? btoa(pem) : pem;
    const extOf = { pem: '.pem', pkcs12: '.p12', jks: '.jks', base64: '.txt' }[b.format];
    const suffix = v.version === c.current ? '' : `-v${v.version}`;
    record(u.username, 'cert.export', 'certificate', `${c.project}/${c.name}`, {
      version: v.version,
      format: b.format,
      private_key: withKey,
    });
    return HttpResponse.json<ExportCertOutputBody>({
      file_name: `${c.name}${suffix}${extOf}`,
      content: btoa(content),
      private_key: withKey,
    });
  }),

  // Expiry webhooks -----------------------------------------------------------
  http.post(`${API}/orgs/:org/settings/expiry-webhooks/test`, async ({ params, request }) => {
    const u = allow(params.org, 'certificates.expiry_reminders', 'edit');
    if (u instanceof Response) return u;
    const b = (await request.json()) as { url: string };
    if (!/^https?:\/\/[^/\s]+/.test(b.url.trim()))
      return invalid('body.url', 'invalid_url', 'scheme must be http or https');
    if (b.url.includes('fail'))
      return invalid('body.url', 'webhook_failed', 'webhook answered 502: bot is down');
    return noContent();
  }),

  // Mail ----------------------------------------------------------------------
  http.get(`${API}/instance/mail`, () => {
    const u = caller();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    return HttpResponse.json<MailSettings>(mailView(certsState().mail));
  }),
  http.put(`${API}/instance/mail`, async ({ request }) => {
    const u = caller();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const b = (await request.json()) as UpdateMailSettingsData['body'];
    const refused = staleAnswer(b.version, mailVersion(certsState().mail));
    if (refused) return refused;
    const bad = mailProblem(b);
    if (bad) return bad;
    const old = certsState().mail;
    certsState().mail = {
      host: b.host.trim(),
      port: b.port,
      security: b.security,
      username: (b.username ?? '').trim(),
      password: b.password === undefined ? (old?.password ?? null) : b.password || null,
      from: b.from.trim(),
      updatedAt: new Date().toISOString(),
    };
    record(u.username, 'mail.update', 'instance', 'mail', { host: b.host.trim() });
    return HttpResponse.json<MailSettings>(mailView(certsState().mail));
  }),
  http.delete(`${API}/instance/mail`, () => {
    const u = caller();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    certsState().mail = null;
    record(u.username, 'mail.update', 'instance', 'mail', { cleared: true });
    return noContent();
  }),
  http.post(`${API}/instance/mail/test`, async ({ request }) => {
    const u = caller();
    if (u instanceof Response) return u;
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const b = (await request.json()) as MailSettingsBody;
    const bad = mailProblem(b);
    if (bad) return bad;
    if (!u.email) return invalid('body', 'no_email', 'your account has no email address');
    const old = certsState().mail;
    const otherTarget =
      old &&
      (b.host.trim() !== old.host || b.port !== old.port || (b.username ?? '').trim() !== old.username);
    if (b.password === undefined && old?.password && otherTarget) {
      return invalid('body.password', 'password_required', 'enter the password again to test another server');
    }
    if (b.host.includes('fail')) return invalid('body', 'mail_send_failed', 'dial tcp: connection refused');
    return noContent();
  }),
];

/** The expiry webhooks as the organization settings show them. */
export function webhookSetting(editable: boolean): WebhookListSetting {
  return {
    value: certsState().webhooks.map((w) => ({ id: w.id, url: w.url, has_secret: Boolean(w.secret) })),
    editable,
  };
}

/** Replaces the expiry webhooks like the server: absent secrets are kept, empty ones removed. */
export function applyWebhooks(list: WebhookInput[]): Response | null {
  const fields: FieldError[] = [];
  list.forEach((w, i) => {
    if (!/^https?:\/\/[^/\s@]+/.test(w.url.trim()))
      fields.push({ location: `body.expiry_webhooks[${i}].url`, code: 'invalid_url' });
  });
  if (list.length > 10) fields.push({ location: 'body.expiry_webhooks', code: 'too_many' });
  if (fields.length) return problem(422, 'validation_failed', fields);
  const old = certsState().webhooks;
  certsState().webhooks = list.map((w) => {
    const prev = w.id ? old.find((o) => o.id === w.id) : undefined;
    return {
      id: prev?.id ?? newId(),
      url: w.url.trim(),
      secret: w.secret === undefined ? (prev?.secret ?? null) : w.secret || null,
    };
  });
  return null;
}

/** Like the server: changes with every save and with removing the settings. */
const mailVersion = (m: MMail | null) => versionOf(m?.updatedAt ?? null);

function mailView(m: MMail | null): MailSettings {
  if (!m)
    return {
      configured: false,
      host: '',
      port: 587,
      security: 'starttls',
      username: '',
      has_password: false,
      from: '',
      version: mailVersion(m),
    };
  return {
    configured: true,
    host: m.host,
    port: m.port,
    security: m.security,
    username: m.username,
    has_password: Boolean(m.password),
    from: m.from,
    updated_at: m.updatedAt,
    version: mailVersion(m),
  };
}

function mailProblem(b: MailSettingsBody): Response | null {
  const fields: FieldError[] = [];
  if (!b.host.trim() || /[\s/:]/.test(b.host.trim()))
    fields.push({ location: 'body.host', code: 'invalid_host' });
  if (!Number.isInteger(b.port) || b.port < 1 || b.port > 65535)
    fields.push({ location: 'body.port', code: 'invalid_port' });
  if (!/^[^@\s<>]+@[^@\s<>]+$|<[^@\s<>]+@[^@\s<>]+>$/.test(b.from.trim()))
    fields.push({ location: 'body.from', code: 'invalid_email' });
  return fields.length ? problem(422, 'validation_failed', fields) : null;
}
