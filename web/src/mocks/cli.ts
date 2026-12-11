/**
 * Mock API of 命令行登录: the confirmation page of `envark login` and the
 * device list in 个人设置. Follows the server's rules (internal/cli/devicelogin):
 *
 * - User codes are 8 letters without vowels, shown as WDJB-MJHT; any case,
 *   spaces and the hyphen are accepted.
 * - A code can be answered once, within 10 minutes. After that it reads as
 *   expired for another 10 minutes, then as unknown.
 * - Each user may enter 10 wrong codes per 15 minutes; then every lookup is
 *   refused with rate_limited.
 * - Allowing a code logs the device in at once (the real device collects its
 *   token on its next poll).
 * - Changing the password or disabling the user ends every command-line login.
 */
import { HttpResponse, http } from 'msw';
import type {
  CliDevice,
  CliLoginRequest,
  CliLoginsOutputBody,
  FieldError,
  Problem,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { db } from './handlers';
import { account } from './membersDb';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';
const ALPHABET = 'BCDFGHJKLMNPQRSTVWXZ';
const MINUTE = 60_000;
const TTL = 10 * MINUTE;
const KEEP_AFTER_EXPIRY = 10 * MINUTE;
const MAX_FAILURES = 10;

interface MRequest {
  userCode: string;
  deviceName: string;
  createdAt: number;
  expiresAt: number;
  decision?: { allowed: boolean; userId: string };
}

interface MLogin {
  id: string;
  userId: string;
  deviceName: string;
  createdAt: string;
  lastUsedAt: string;
  /** The password when the device logged in; a new password ends the login. */
  password: string;
}

interface CliState {
  requests: MRequest[];
  logins: MLogin[];
  /** Wrong codes entered, by user id. */
  failures: Record<string, number>;
}

function seed(): CliState {
  const now = Date.now();
  const alice = db.users.find((u) => u.username === 'alice');
  const ago = (ms: number) => new Date(now - ms).toISOString();
  return {
    requests: [
      { userCode: 'WDJB-MJHT', deviceName: 'alice-macbook', createdAt: now, expiresAt: now + TTL },
      {
        userCode: 'BCDF-GHJK',
        deviceName: 'old-laptop',
        createdAt: now - TTL - MINUTE,
        expiresAt: now - MINUTE,
      },
    ],
    logins: alice
      ? [
          {
            id: newId(),
            userId: alice.id,
            deviceName: 'alice-thinkpad',
            createdAt: ago(3 * 86_400_000),
            lastUsedAt: ago(5 * MINUTE),
            password: alice.password,
          },
          {
            id: newId(),
            userId: alice.id,
            deviceName: 'build-box',
            createdAt: ago(40 * 86_400_000),
            lastUsedAt: ago(2 * 86_400_000),
            password: alice.password,
          },
        ]
      : [],
    failures: {},
  };
}

let state = seed();

export function cliState(): CliState {
  return state;
}

export function resetCli() {
  state = seed();
}

/** Adds a device waiting for confirmation, for tests and the dev console. */
export function addCliRequest(userCode: string, deviceName: string, expiresInMs = TTL) {
  const now = Date.now();
  state.requests.push({ userCode, deviceName, createdAt: now, expiresAt: now + expiresInMs });
}

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

function requireUser(): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  return u;
}

/** The canonical form of a typed code, or undefined. */
function normalize(code: string): string | undefined {
  const raw = code.toUpperCase().replace(/[\s-]/g, '');
  if (raw.length !== 8 || [...raw].some((c) => !ALPHABET.includes(c))) return undefined;
  return `${raw.slice(0, 4)}-${raw.slice(4)}`;
}

function status(r: MRequest, now = Date.now()): CliLoginRequest['status'] {
  if (r.decision) return r.decision.allowed ? 'allowed' : 'denied';
  return now >= r.expiresAt ? 'expired' : 'pending';
}

function view(r: MRequest): CliLoginRequest {
  return {
    user_code: r.userCode,
    device_name: r.deviceName,
    created_at: new Date(r.createdAt).toISOString(),
    expires_at: new Date(r.expiresAt).toISOString(),
    status: status(r),
  };
}

/** Looks a code up for the user; wrong codes count against the limit. */
function find(u: MUser, code: string): MRequest | Response {
  if ((state.failures[u.id] ?? 0) >= MAX_FAILURES) return problem(429, 'rate_limited');
  const uc = normalize(decodeURIComponent(code));
  const now = Date.now();
  const r = uc && state.requests.find((x) => x.userCode === uc && now < x.expiresAt + KEEP_AFTER_EXPIRY);
  if (!r) {
    state.failures[u.id] = (state.failures[u.id] ?? 0) + 1;
    return problem(404, 'cli_code_invalid');
  }
  return r;
}

function audit(actor: string, action: string, resource: string, detail: Record<string, unknown>) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: 'user',
    actor,
    action,
    resourceType: 'cli',
    resource,
    result: action === 'cli.login_denied' ? 'denied' : 'success',
    ip: '127.0.0.1',
    detail,
  });
}

function decide(u: MUser, code: string, allowed: boolean) {
  const r = find(u, code);
  if (r instanceof Response) return r;
  const s = status(r);
  if (s === 'expired') return problem(410, 'cli_code_expired');
  if (s !== 'pending') return problem(409, 'cli_code_used');
  r.decision = { allowed, userId: u.id };
  if (allowed) {
    const at = new Date().toISOString();
    state.logins.unshift({
      id: newId(),
      userId: u.id,
      deviceName: r.deviceName,
      createdAt: at,
      lastUsedAt: at,
      password: u.password,
    });
    audit(u.username, 'cli.login', r.deviceName, { user_code: r.userCode });
  } else {
    audit(u.username, 'cli.login_denied', r.deviceName, { user_code: r.userCode });
  }
  return HttpResponse.json<CliLoginRequest>(view(r));
}

/** Logins still valid: the password is unchanged since the device logged in. */
function loginsOf(u: MUser): MLogin[] {
  state.logins = state.logins.filter((l) => {
    const owner = db.users.find((x) => x.id === l.userId);
    return owner && owner.password === l.password && !account(owner).disabled;
  });
  return state.logins.filter((l) => l.userId === u.id);
}

function deviceView(l: MLogin): CliDevice {
  return { id: l.id, name: l.deviceName, created_at: l.createdAt, last_used_at: l.lastUsedAt };
}

export const cliHandlers = [
  http.get(`${API}/auth/cli/requests/:code`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const r = find(u, String(params.code));
    if (r instanceof Response) return r;
    return HttpResponse.json<CliLoginRequest>(view(r));
  }),
  http.post(`${API}/auth/cli/requests/:code/allow`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return decide(u, String(params.code), true);
  }),
  http.post(`${API}/auth/cli/requests/:code/deny`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return decide(u, String(params.code), false);
  }),
  http.get(`${API}/me/cli-logins`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    return HttpResponse.json<CliLoginsOutputBody>({ logins: loginsOf(u).map(deviceView) });
  }),
  http.delete(`${API}/me/cli-logins/:id`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const login = loginsOf(u).find((l) => l.id === params.id);
    if (!login) return problem(404, 'not_found');
    state.logins = state.logins.filter((l) => l !== login);
    audit(u.username, 'cli.revoke', login.deviceName, {});
    return new HttpResponse(null, { status: 204 });
  }),
];
