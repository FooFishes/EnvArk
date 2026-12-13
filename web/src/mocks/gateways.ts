/**
 * Mock API of gateways in private networks (同步与轮换 › 内网网关),
 * following internal/gateway: everyone in the organization sees the names,
 * the 内网网关 settings item shows where they run and deletes them, and a
 * gateway that database connections use cannot be deleted. Adding a gateway
 * or registering one again gives a one-time command; the gateway shows in
 * the list only once envarkd registers, which the mock never does.
 */
import { HttpResponse, http } from 'msw';
import type { Gateway, Problem } from '@/api/gen/types.gen';
import { databasesThrough } from './databases';
import type { MUser } from './db';
import { db } from './handlers';
import { account, can } from './membersDb';

const ORG = '/api/v1/orgs/:org';
const SESSION_KEY = 'envark.mock.session';
const ITEM = 'sync.gateways';
const DAY = 86_400_000;
const NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

interface MGateway {
  name: string;
  online: boolean;
  connectedAt?: string;
  address: string;
  hostname: string;
  version: string;
  expiresAt: string;
  createdBy: string;
  createdAt: string;
}

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const ahead = (ms: number) => new Date(Date.now() + ms).toISOString();

function seed(): MGateway[] {
  return [
    {
      name: 'office',
      online: true,
      connectedAt: ago(3 * 3_600_000),
      address: '203.0.113.24',
      hostname: 'gw-01.office.internal',
      version: '0.9.0',
      expiresAt: ahead(24 * DAY),
      createdBy: 'alice',
      createdAt: ago(30 * DAY),
    },
    {
      name: 'idc-backup',
      online: false,
      connectedAt: ago(5 * DAY),
      address: '198.51.100.7',
      hostname: 'bastion.idc.internal',
      version: '0.9.0',
      expiresAt: ahead(12 * DAY),
      createdBy: 'alice',
      createdAt: ago(60 * DAY),
    },
  ];
}

let gateways: MGateway[] = [];
let seeded = false;

function current(): MGateway[] {
  if (!seeded) {
    gateways = seed();
    seeded = true;
  }
  return gateways;
}

export function resetGateways() {
  seeded = false;
}

/** Whether a gateway of this name exists. */
export function gatewayExists(name: string): boolean {
  return current().some((g) => g.name === name);
}

/** Whether a gateway is online. */
export function gatewayOnline(name: string): boolean {
  return current().some((g) => g.name === name && g.online);
}

function problem(status: number, code: string) {
  const body: Problem = { status, code, title: code, errors: [] };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function fieldProblem(location: string, code: string, status = 422, top = 'validation_failed') {
  const body: Problem = { status, code: top, title: top, errors: [{ location, code, message: code }] };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function token(name: string) {
  const bytes = crypto.getRandomValues(new Uint8Array(32));
  const text = btoa(String.fromCharCode(...bytes))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '');
  return {
    name,
    token: `egw_${text}`,
    expires_at: ahead(3_600_000),
    server: globalThis.location?.origin ?? '',
  };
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

const level = (u: MUser) => ({
  view: u.role === 'org_admin' || u.role === 'auditor' || can(u, ITEM, 'view'),
  edit: u.role === 'org_admin' || can(u, ITEM, 'edit'),
});

function view(u: MUser, g: MGateway): Gateway {
  const l = level(u);
  return {
    name: g.name,
    online: g.online,
    connected_at: g.connectedAt,
    address: l.view ? g.address : undefined,
    hostname: l.view ? g.hostname : undefined,
    version: l.view ? g.version : undefined,
    expires_at: l.view ? g.expiresAt : undefined,
    databases: databasesThrough(g.name),
    created_by: g.createdBy,
    created_at: g.createdAt,
    can: { delete: l.edit },
  };
}

export const gatewayHandlers = [
  http.get(`${ORG}/gateways`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    return HttpResponse.json({ enabled: true, gateways: current().map((g) => view(u, g)) });
  }),

  http.post(`${ORG}/gateways`, async ({ params, request }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!level(u).edit) return problem(403, 'forbidden');
    const { name = '' } = (await request.json()) as { name?: string };
    const n = name.trim();
    if (!NAME.test(n)) return fieldProblem('body.name', 'invalid_gateway_name');
    if (gatewayExists(n)) return fieldProblem('body.name', 'name_taken', 409, 'name_taken');
    return HttpResponse.json(token(n), { status: 201 });
  }),

  http.post(`${ORG}/gateways/:name/token`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!level(u).edit) return problem(403, 'forbidden');
    if (!gatewayExists(String(params.name))) return problem(404, 'gateway_not_found');
    return HttpResponse.json(token(String(params.name)), { status: 201 });
  }),

  http.delete(`${ORG}/gateways/:name`, ({ params }) => {
    const u = caller(params.org);
    if (u instanceof Response) return u;
    if (!level(u).edit) return problem(403, 'forbidden');
    const g = current().find((x) => x.name === params.name);
    if (!g) return problem(404, 'gateway_not_found');
    if (databasesThrough(g.name) > 0) return problem(409, 'gateway_in_use');
    gateways = current().filter((x) => x !== g);
    return new HttpResponse(null, { status: 204 });
  }),
];
