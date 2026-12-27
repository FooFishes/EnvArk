/**
 * Mock state of 证书: hosted certificates with their versions, the
 * organization's expiry webhooks and the instance's SMTP server. The mock
 * cannot parse real files; uploads are read from their names (see certs.ts).
 */
import type { CertDetails, CertInfo, CertSummary } from '@/api/gen/types.gen';
import { newId } from './db';
import { db } from './handlers';

export const DAY = 86_400_000;
export const DEFAULT_REMINDERS = [30, 14, 7, 1];

export interface MCertVersion {
  version: number;
  sourceFormat: CertSummary['source_format'];
  fileName: string;
  size: number;
  details: CertDetails;
  hasKey: boolean;
  uploadedBy: string;
  uploadedAt: string;
}

export interface MCert {
  id: string;
  /** The project the certificate belongs to. */
  project: string;
  name: string;
  category: CertSummary['category'];
  current: number;
  versions: MCertVersion[];
  createdAt: string;
  updatedAt: string;
}

export interface MWebhook {
  id: string;
  url: string;
  secret: string | null;
}

export interface MMail {
  host: string;
  port: number;
  security: 'starttls' | 'tls' | 'none';
  username: string;
  password: string | null;
  from: string;
  updatedAt: string;
}

export interface CertsState {
  certs: MCert[];
  webhooks: MWebhook[];
  mail: MMail | null;
}

export function reminderPoints(): number[] {
  return db.org.expiryReminders ?? db.limits.reminders ?? DEFAULT_REMINDERS;
}

/** Days until expiry, a started day counting as one; 0 once expired. */
export function daysLeft(notAfter: string, now = Date.now()): number {
  const ms = Date.parse(notAfter) - now;
  return ms <= 0 ? 0 : Math.ceil(ms / DAY);
}

export function statusOf(notAfter: string | undefined, now = Date.now()): CertSummary['status'] {
  if (!notAfter) return 'none';
  const left = daysLeft(notAfter, now);
  if (left === 0) return 'expired';
  return left <= Math.max(...reminderPoints()) ? 'expiring' : 'valid';
}

const iso = (ms: number) => new Date(ms).toISOString();

export function dn(cn: string, org?: string) {
  const attributes = [{ type: 'CN', value: cn }];
  if (org) attributes.push({ type: 'O', value: org });
  return { text: attributes.map((a) => `${a.type}=${a.value}`).join(', '), attributes };
}

export function hex(n: number, seed: string): string {
  let h = 0;
  for (const c of seed) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  const out: string[] = [];
  for (let i = 0; i < n; i++) {
    h = (h * 1103515245 + 12345) >>> 0;
    out.push(((h >>> 16) & 0xff).toString(16).padStart(2, '0').toUpperCase());
  }
  return out.join(':');
}

export interface FakeCert {
  cn: string;
  dns?: string[];
  issuer?: string;
  notBefore: number;
  notAfter: number;
  publicKey?: string;
  eku?: string[];
  chainComplete?: boolean;
  /** Certificates in the chain, leaf included. */
  chain?: number;
  key?: string;
  alias?: string;
}

function leaf(f: FakeCert): CertInfo {
  const issuer = f.issuer ?? 'R11';
  return {
    version: 3,
    subject: dn(f.cn),
    issuer: dn(issuer, "Let's Encrypt"),
    serial: hex(16, f.cn),
    not_before: iso(f.notBefore),
    not_after: iso(f.notAfter),
    san: { dns: f.dns ?? [f.cn], ip: [], email: [], uri: [] },
    public_key: f.publicKey ?? 'ECDSA P-256',
    signature_algorithm: 'SHA256-RSA',
    key_usage: ['digital_signature', 'key_encipherment'],
    ext_key_usage: f.eku ?? ['server_auth', 'client_auth'],
    basic_constraints: { present: true, is_ca: false },
    sha1: hex(20, `${f.cn}1`),
    sha256: hex(32, `${f.cn}256`),
    ocsp: ['http://r11.o.lencr.org'],
    crl: [],
    issuing_certificate_urls: ['http://r11.i.lencr.org/'],
    self_signed: false,
    extensions: [
      { oid: '1.3.6.1.4.1.11129.2.4.2', name: 'sct_list', critical: false, count: 2, value: '0481F200F0' },
      {
        oid: '2.5.29.32',
        name: 'certificate_policies',
        critical: false,
        items: ['2.23.140.1.2.1'],
        value: '300A3008060667810C010201',
      },
    ],
  };
}

function issuerCert(cn: string, f: FakeCert): CertInfo {
  return {
    ...leaf({ ...f, cn, dns: [] }),
    subject: dn(cn, "Let's Encrypt"),
    issuer: dn('ISRG Root X1', 'Internet Security Research Group'),
    san: { dns: [], ip: [], email: [], uri: [] },
    public_key: 'RSA 2048',
    key_usage: ['digital_signature', 'cert_sign', 'crl_sign'],
    basic_constraints: { present: true, is_ca: true, max_path_len: 0 },
    extensions: [],
  };
}

export function fakeDetails(f: FakeCert): CertDetails {
  const complete = f.chainComplete ?? true;
  const chain = complete ? Math.max(f.chain ?? 2, 1) : 1;
  const certificates = [leaf(f)];
  for (let i = 1; i < chain; i++) certificates.push(issuerCert(f.issuer ?? 'R11', f));
  return {
    certificates,
    chain_length: chain,
    chain_complete: complete,
    missing_issuer: complete ? undefined : dn(f.issuer ?? 'R11', "Let's Encrypt"),
    private_key: f.key ? { algorithm: f.key } : undefined,
    alias: f.alias,
  };
}

/** A key-only upload, such as an Apple .p8 key. */
export function keyOnlyDetails(algorithm = 'ECDSA P-256'): CertDetails {
  return { certificates: [], chain_length: 0, chain_complete: false, private_key: { algorithm } };
}

function version(
  n: number,
  sourceFormat: MCertVersion['sourceFormat'],
  fileName: string,
  details: CertDetails,
  uploadedBy: string,
  uploadedAt: number,
): MCertVersion {
  return {
    version: n,
    sourceFormat,
    fileName,
    size: 1800 + details.certificates.length * 1300 + (details.private_key ? 240 : 0),
    details,
    hasKey: Boolean(details.private_key),
    uploadedBy,
    uploadedAt: iso(uploadedAt),
  };
}

/** Where each seeded certificate lives. */
const seedProjects: Record<string, string> = {
  'api-example-com': 'payment-api',
  'wechat-pay-merchant': 'payment-api',
  'shop-example-com': 'web-app',
  'www-example-com': 'web-app',
  'legacy-admin': 'web-app',
  'apns-prod': 'mobile-app',
  'apns-auth-key': 'mobile-app',
  'mtls-gateway': 'shared',
};

function cert(name: string, category: MCert['category'], versions: MCertVersion[]): MCert {
  const last = versions[versions.length - 1] as MCertVersion;
  const first = versions[0] as MCertVersion;
  return {
    id: newId(),
    project: seedProjects[name] ?? 'payment-api',
    name,
    category,
    current: last.version,
    versions,
    createdAt: first.uploadedAt,
    updatedAt: last.uploadedAt,
  };
}

function seed(): CertsState {
  const now = Date.now();
  // A little before the day boundary, so the days left read as whole numbers.
  const at = (days: number) => now + days * DAY - 3_600_000;
  const lifetime = (days: number, total = 90) => ({ notBefore: at(days - total), notAfter: at(days) });
  const api = (n: number, days: number, complete: boolean) =>
    version(
      n,
      'pem',
      'api.example.com.pem',
      fakeDetails({
        cn: 'api.example.com',
        dns: ['api.example.com', 'api-internal.example.com'],
        ...lifetime(days),
        chainComplete: complete,
        key: 'ECDSA P-256',
      }),
      n === 1 ? 'alice' : 'dave',
      at(days - 90),
    );
  return {
    certs: [
      cert('api-example-com', 'web', [api(1, -173, true), api(2, -83, true), api(3, 7, false)]),
      cert('shop-example-com', 'web', [
        version(
          1,
          'pem',
          'shop.example.com.pem',
          fakeDetails({ cn: 'shop.example.com', ...lifetime(93), key: 'ECDSA P-256' }),
          'alice',
          at(3),
        ),
      ]),
      cert('www-example-com', 'web', [
        version(
          1,
          'pem',
          'www.example.com.crt',
          fakeDetails({
            cn: 'www.example.com',
            dns: ['www.example.com', 'example.com'],
            ...lifetime(210, 365),
            key: 'RSA 2048',
            publicKey: 'RSA 2048',
          }),
          'alice',
          at(-155),
        ),
      ]),
      cert('wechat-pay-merchant', 'payment', [
        version(
          1,
          'pkcs12',
          'apiclient_cert.p12',
          fakeDetails({
            cn: '1900000109',
            dns: [],
            issuer: 'Tenpay.com Root CA',
            ...lifetime(21, 1825),
            eku: ['client_auth'],
            key: 'RSA 2048',
            publicKey: 'RSA 2048',
            chain: 1,
          }),
          'alice',
          at(-1800),
        ),
      ]),
      cert('apns-prod', 'mobile', [
        version(
          1,
          'pkcs12',
          'apns-prod.p12',
          fakeDetails({
            cn: 'Apple Push Services: com.example.app',
            dns: [],
            issuer: 'Apple Worldwide Developer Relations Certification Authority',
            ...lifetime(180, 395),
            eku: ['client_auth'],
            key: 'RSA 2048',
            publicKey: 'RSA 2048',
          }),
          'dave',
          at(-215),
        ),
      ]),
      cert('apns-auth-key', 'mobile', [
        version(1, 'pkcs8', 'AuthKey_8KZ7QW3L2D.p8', keyOnlyDetails(), 'dave', at(-40)),
      ]),
      cert('mtls-gateway', 'client', [
        version(
          1,
          'jks',
          'gateway-client.jks',
          fakeDetails({
            cn: 'gateway.internal.example.com',
            dns: [],
            issuer: 'Example Internal CA',
            ...lifetime(320, 365),
            eku: ['client_auth'],
            key: 'RSA 3072',
            publicKey: 'RSA 3072',
            alias: 'gateway',
          }),
          'alice',
          at(-45),
        ),
      ]),
      cert('legacy-admin', 'web', [
        version(
          1,
          'pem',
          'admin.example.com.pem',
          fakeDetails({ cn: 'admin.example.com', ...lifetime(-4), key: 'ECDSA P-256' }),
          'alice',
          at(-94),
        ),
      ]),
    ],
    webhooks: [],
    mail: null,
  };
}

let state: CertsState = seed();

export function certsState(): CertsState {
  return state;
}

export function resetCerts() {
  state = seed();
}

/** Whether the project holds a certificate of this name. */
export function certExists(project: string, name: string): boolean {
  return certsState().certs.some((c) => c.project === project && c.name === name);
}

/** For tests: outgoing mail as an instance administrator would have set it up. */
export function setUpMail() {
  certsState().mail = {
    host: 'smtp.example.com',
    port: 587,
    security: 'starttls',
    username: '',
    password: null,
    from: 'envark@example.com',
    updatedAt: new Date().toISOString(),
  };
}
