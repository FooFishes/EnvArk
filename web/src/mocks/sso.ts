/**
 * Mock API of 单点登录 and Passkey: identity providers (实例设置 › 身份提供方),
 * the OIDC round trip, login links, the WebAuthn ceremonies and the ways of
 * logging in the instance allows. Follows the server's rules (internal/sso,
 * internal/identity):
 *
 * - Saving a provider checks it first. In the mock, issuers on a `.invalid`
 *   host cannot be reached, issuers on a `missing.` host answer 404, and the
 *   client secret `wrong-secret` is refused.
 * - The mock provider approves at once as the first user bound to it. Without
 *   one it is whoever was added with an email and no password, who gets bound;
 *   without either the callback answers sso_no_account.
 * - No mail goes out: the token of a login link is the address itself.
 * - Every Passkey challenge is answered at most once, and an answer must carry
 *   the challenge it answers.
 */
import { HttpResponse, http } from 'msw';
import type {
  BoundIdentity,
  CreatePasskeyInputBody,
  EmailLoginOutputBody,
  FieldError,
  IdentityProvider,
  IdentityProviderBody,
  IdentityProvidersOutputBody,
  LoginSettingsOutputBody,
  PasskeyAssertionInputBody,
  PasskeyView,
  Problem,
  ProvidersOutputBody,
  SsoCallbackInputBody,
  SsoCallbackOutputBody,
  SsoReauthInputBody,
  SsoStartInputBody,
  UpdateIdentityProviderData,
  UpdateLoginSettingsInputBody,
} from '@/api/gen/types.gen';
import { isEmail } from '@/lib/email';
import { certsState } from './certsDb';
import { type MUser, newId } from './db';
import { db, markVerified, requireRecentAuth } from './handlers';
import { account } from './membersDb';
import { staleAnswer, versionOf } from './version';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';
const MAX_PASSKEYS = 10;

export interface MIdp {
  id: string;
  name: string;
  issuer: string;
  clientId: string;
  clientSecret: string;
  updatedAt: string;
  updatedBy?: string;
}

export interface MPasskey {
  id: string;
  /** base64url credential id, as the browser reports it. */
  credentialId: string;
  name: string;
  createdAt: string;
  lastUsedAt?: string;
}

interface Pending {
  provider: string;
  code: string;
  redirect?: string;
  /** Set when a logged-in user confirms their identity again, or binds the provider. */
  user?: { id: string; mode: 'reauth' | 'bind' };
}

/** An identity at a provider that logs a user in. */
interface MIdentity {
  userId: string;
  idpId: string;
  email?: string;
  boundAt: string;
  lastUsedAt?: string;
}

type Policy = Pick<
  LoginSettingsOutputBody,
  'password' | 'sso' | 'passkey' | 'email_link' | 'allowed_domains'
>;

interface SsoState {
  /** WebAuthn is configured (ENVARK_PUBLIC_URL is set). */
  passkey: boolean;
  idps: MIdp[];
  identities: MIdentity[];
  /** The ways of logging in the instance allows. */
  policy: Policy;
  /** The addresses with an unused login link, and where each goes afterwards. */
  links: Record<string, string | undefined>;
  passkeys: Record<string, MPasskey[]>;
  /** Outstanding challenges by `reg|login|reauth:<user id>`, and `only` for a login by Passkey alone. */
  challenges: Record<string, string>;
  /** Started logins at a provider, by state. */
  pending: Record<string, Pending>;
}

function seed(): SsoState {
  const at = new Date(Date.now() - 40 * 86_400_000).toISOString();
  return {
    passkey: true,
    idps: [
      {
        id: '0193a000-0000-7000-8000-00000000a001',
        name: 'Authentik',
        issuer: 'https://auth.example.com/application/o/envark/',
        clientId: 'envark-console',
        clientSecret: 'authentik-secret',
        updatedAt: at,
        updatedBy: 'alice',
      },
      {
        id: '0193a000-0000-7000-8000-00000000a002',
        name: 'Keycloak',
        issuer: 'https://sso.example.com/realms/main',
        clientId: 'envark',
        clientSecret: 'keycloak-secret',
        updatedAt: at,
        updatedBy: 'alice',
      },
    ],
    identities: [],
    policy: { password: true, sso: true, passkey: true, email_link: false, allowed_domains: [] },
    links: {},
    passkeys: {},
    challenges: {},
    pending: {},
  };
}

let state = seed();

export function ssoState(): SsoState {
  return state;
}

export function resetSso() {
  state = seed();
}

// Shared with the auth and member mocks ------------------------------------------

/** Second factors the user has bound, in the server's order. */
export function mfaMethods(u: MUser): ('totp' | 'passkey')[] {
  const out: ('totp' | 'passkey')[] = [];
  if (u.totp) out.push('totp');
  if (state.passkey && state.passkeys[u.id]?.length) out.push('passkey');
  return out;
}

/** The identities a user logs in with, by the name of their provider. */
export function identitiesOf(u: MUser): BoundIdentity[] {
  return state.identities
    .filter((i) => i.userId === u.id)
    .flatMap((i) => {
      const idp = idpById(i.idpId);
      return idp
        ? [{ id: idp.id, name: idp.name, email: i.email, bound_at: i.boundAt, last_used_at: i.lastUsedAt }]
        : [];
    })
    .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
}

export const loginPolicy = (): Policy => state.policy;

const mailMissing = () => certsState().mail === null;

/** Whether a password logs this user in: the instance allows it, or they administer the instance. */
export const mayUsePassword = (u: MUser) => state.policy.password || u.instanceAdmin;

/** Whether an allowed password or identity is left to log in with, besides the one given up. */
export function hasLogin(u: MUser, without?: 'password' | { idp: string }): boolean {
  if (u.password && without !== 'password' && mayUsePassword(u)) return true;
  const gone = typeof without === 'object' ? without.idp : undefined;
  return state.policy.sso && state.identities.some((i) => i.userId === u.id && i.idpId !== gone);
}

export function idpById(id: unknown): MIdp | undefined {
  return state.idps.find((p) => p.id === id);
}

function bind(u: MUser, idp: MIdp): MIdentity {
  const identity: MIdentity = {
    userId: u.id,
    idpId: idp.id,
    email: u.email ?? undefined,
    boundAt: new Date().toISOString(),
  };
  state.identities.push(identity);
  return identity;
}

/** Logs the user in, up to the second factor they have; the answer of every such login. */
function logIn(u: MUser): EmailLoginOutputBody {
  const methods = mfaMethods(u);
  localStorage.setItem(SESSION_KEY, methods.length ? `pending:${u.username}` : u.username);
  if (!methods.length) {
    markVerified();
    record(u.username, 'auth.login', 'user', u.username);
  }
  return { mfa_required: methods.length > 0, mfa_methods: methods, username: u.username };
}

function addPasskey(userId: string, credentialId: string, name: string): MPasskey {
  const pk: MPasskey = { id: newId(), credentialId, name, createdAt: new Date().toISOString() };
  state.passkeys[userId] = [...(state.passkeys[userId] ?? []), pk];
  return pk;
}

/**
 * Checks a Passkey answer for login or reauth and consumes its challenge.
 * Returns the error answer, or null when the Passkey was accepted.
 */
export function checkPasskeyAnswer(u: MUser, purpose: 'login' | 'reauth', answer: unknown): Response | null {
  const key = `${purpose}:${u.id}`;
  const challenge = state.challenges[key];
  delete state.challenges[key];
  if (!challenge) return problem(409, 'challenge_expired');
  const cd = clientData(answer);
  const pk = state.passkeys[u.id]?.find((p) => p.credentialId === credentialId(answer));
  if (!pk || cd?.type !== 'webauthn.get' || cd.challenge !== challenge) {
    return purpose === 'reauth'
      ? problem(401, 'invalid_credentials')
      : invalid([{ location: 'body.credential', code: 'invalid_passkey' }]);
  }
  pk.lastUsedAt = new Date().toISOString();
  return null;
}

// Helpers -----------------------------------------------------------------------

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const invalid = (fields: FieldError[]) => problem(422, 'validation_failed', fields);
const noContent = () => new HttpResponse(null, { status: 204 });

function sessionUser(): { user: MUser; pending: boolean } | null {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return null;
  const pending = raw.startsWith('pending:');
  const user = db.users.find((u) => u.username === raw.replace('pending:', ''));
  return user ? { user, pending } : null;
}

function requireUser(): MUser | Response {
  const s = sessionUser();
  if (!s || account(s.user).disabled) return problem(401, 'unauthenticated');
  if (s.pending) return problem(401, 'mfa_required');
  return s.user;
}

function requireInstanceAdmin(): MUser | Response {
  const u = requireUser();
  if (u instanceof Response) return u;
  return u.instanceAdmin ? u : problem(403, 'forbidden');
}

function record(
  actor: string,
  action: string,
  resourceType: string,
  resource: string,
  detail: Record<string, unknown> = {},
) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: 'user',
    actor,
    action,
    resourceType,
    resource,
    result: action === 'auth.login_failed' ? 'failure' : 'success',
    ip: '127.0.0.1',
    detail,
  });
}

function toB64url(bytes: Uint8Array): string {
  let bin = '';
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromB64url(s: string): Uint8Array {
  const b64 = s.replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4));
  return Uint8Array.from(bin, (c) => c.charCodeAt(0));
}

const randomToken = () => toB64url(crypto.getRandomValues(new Uint8Array(32)));

function clientData(answer: unknown): { type?: string; challenge?: string } | null {
  const raw = (answer as { response?: { clientDataJSON?: unknown } } | null)?.response?.clientDataJSON;
  if (typeof raw !== 'string') return null;
  try {
    return JSON.parse(new TextDecoder().decode(fromB64url(raw)));
  } catch {
    return null;
  }
}

function credentialId(answer: unknown): string | undefined {
  const id = (answer as { id?: unknown } | null)?.id;
  return typeof id === 'string' ? id : undefined;
}

const rpId = () => globalThis.location?.hostname || 'localhost';

function passkeyView(p: MPasskey): PasskeyView {
  return { id: p.id, name: p.name, created_at: p.createdAt, last_used_at: p.lastUsedAt };
}

function requestOptions(u: MUser, purpose: 'login' | 'reauth') {
  const challenge = randomToken();
  state.challenges[`${purpose}:${u.id}`] = challenge;
  return {
    options: {
      challenge,
      timeout: 300_000,
      rpId: rpId(),
      allowCredentials: (state.passkeys[u.id] ?? []).map((p) => ({ type: 'public-key', id: p.credentialId })),
      userVerification: 'preferred',
    },
  };
}

function idpView(p: MIdp, withUsers = false): IdentityProvider {
  // The mock instance has one organization, which every user belongs to.
  const users = db.users
    .filter((u) => state.identities.some((i) => i.userId === u.id && i.idpId === p.id))
    .sort((a, b) => a.username.toLowerCase().localeCompare(b.username.toLowerCase()))
    .map((u) => ({
      username: u.username,
      display_name: u.displayName || undefined,
      org: { slug: db.org.slug, name: db.org.name },
      other_login: hasLogin(u, { idp: p.id }),
    }));
  return {
    id: p.id,
    name: p.name,
    protocol: 'oidc',
    issuer: p.issuer,
    client_id: p.clientId,
    user_count: users.length,
    users: withUsers ? users : [],
    updated_at: p.updatedAt,
    updated_by: p.updatedBy,
    version: idpVersion(p),
  };
}

/** Like the server: the Client Secret is never shown, and an empty one keeps what is stored. */
const idpVersion = (p: MIdp) => versionOf(p.name, p.issuer, p.clientId);

function validIssuer(raw: string): boolean {
  let u: URL;
  try {
    u = new URL(raw);
  } catch {
    return false;
  }
  if (!u.host || u.search || u.hash || u.username || u.password) return false;
  if (u.protocol === 'https:') return true;
  return u.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(u.hostname);
}

/** Field errors of the form, without contacting the provider. */
function validate(b: IdentityProviderBody, creating: boolean): FieldError[] {
  const fields: FieldError[] = [];
  if (!b.name || [...b.name].length > 64) fields.push({ location: 'body.name', code: 'invalid_name' });
  if (!validIssuer(b.issuer)) fields.push({ location: 'body.issuer', code: 'invalid_issuer' });
  if (!b.client_id) fields.push({ location: 'body.client_id', code: 'required' });
  if (creating && !b.client_secret) fields.push({ location: 'body.client_secret', code: 'required' });
  return fields;
}

/** The mock's stand-in for contacting the provider; see the file comment. */
function check(issuer: string, secret: string): Response | null {
  const host = new URL(issuer).hostname;
  const failed = (location: string, code: string, value?: unknown) =>
    problem(422, 'idp_check_failed', [{ location, code, value }]);
  if (host.endsWith('.invalid')) return failed('body.issuer', 'discovery_unreachable');
  if (host.startsWith('missing.')) return failed('body.issuer', 'discovery_status', 404);
  if (secret === 'wrong-secret') return failed('body.client_secret', 'invalid_client');
  return null;
}

function trimmed(b: IdentityProviderBody): IdentityProviderBody {
  return { ...b, name: b.name.trim(), issuer: b.issuer.trim(), client_id: b.client_id.trim() };
}

const nameTaken = (name: string, except?: string) =>
  state.idps.some((p) => p.id !== except && p.name.toLowerCase() === name.toLowerCase());

const localPath = (p: string | undefined) =>
  p?.startsWith('/') && !p.startsWith('//') && !p.startsWith('/\\') ? p : undefined;

function startAt(provider: MIdp, redirect: string | undefined, user?: Pending['user']) {
  const s = randomToken();
  const code = randomToken();
  state.pending[s] = { provider: provider.id, code, redirect: localPath(redirect), user };
  // The mock provider approves at once and sends the browser straight back.
  const q = new URLSearchParams({ state: s, code });
  return HttpResponse.json({ authorization_url: `/auth/oidc/callback?${q}` });
}

function loginSettings(): LoginSettingsOutputBody {
  const p = state.policy;
  return {
    ...p,
    missing: mailMissing() ? 'mail_not_configured' : undefined,
    version: versionOf(p.password, p.sso, p.passkey, p.email_link, p.allowed_domains.join(' ')),
  };
}

// Handlers ----------------------------------------------------------------------

export const ssoHandlers = [
  // Identity providers ----------------------------------------------------------
  http.get(`${API}/instance/idps`, () => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    const providers = [...state.idps]
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map((p) => idpView(p, true));
    const callback_url = `${globalThis.location?.origin ?? 'https://envark.example.com'}/auth/oidc/callback`;
    return HttpResponse.json<IdentityProvidersOutputBody>({ providers, callback_url });
  }),

  http.post(`${API}/instance/idps`, async ({ request }) => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    const b = trimmed((await request.json()) as IdentityProviderBody);
    const fields = validate(b, true);
    if (fields.length) return invalid(fields);
    const failed = check(b.issuer, b.client_secret ?? '');
    if (failed) return failed;
    if (nameTaken(b.name)) return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    const p: MIdp = {
      id: newId(),
      name: b.name,
      issuer: b.issuer,
      clientId: b.client_id,
      clientSecret: b.client_secret ?? '',
      updatedAt: new Date().toISOString(),
      updatedBy: u.username,
    };
    state.idps.push(p);
    record(u.username, 'idp.create', 'idp', p.name, { issuer: p.issuer });
    return HttpResponse.json(idpView(p), { status: 201 });
  }),

  http.put(`${API}/instance/idps/:id`, async ({ params, request }) => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    const p = idpById(params.id);
    if (!p) return problem(404, 'not_found');
    const sent = (await request.json()) as UpdateIdentityProviderData['body'];
    const refused = staleAnswer(sent.version, idpVersion(p));
    if (refused) return refused;
    const b = trimmed(sent);
    const fields = validate(b, false);
    if (fields.length) return invalid(fields);
    const secret = b.client_secret || p.clientSecret;
    const failed = check(b.issuer, secret);
    if (failed) return failed;
    if (nameTaken(b.name, p.id))
      return problem(409, 'name_taken', [{ location: 'body.name', code: 'name_taken' }]);
    Object.assign(p, {
      name: b.name,
      issuer: b.issuer,
      clientId: b.client_id,
      clientSecret: secret,
      updatedAt: new Date().toISOString(),
      updatedBy: u.username,
    });
    record(u.username, 'idp.update', 'idp', p.name, { issuer: p.issuer });
    return HttpResponse.json(idpView(p));
  }),

  http.delete(`${API}/instance/idps/:id`, ({ params }) => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    const p = idpById(params.id);
    if (!p) return problem(404, 'not_found');
    state.idps = state.idps.filter((x) => x.id !== p.id);
    state.identities = state.identities.filter((i) => i.idpId !== p.id);
    record(u.username, 'idp.delete', 'idp', p.name);
    return noContent();
  }),

  // The ways of logging in -------------------------------------------------------
  http.get(`${API}/auth/providers`, () => {
    const p = state.policy;
    return HttpResponse.json<ProvidersOutputBody>({
      password: p.password,
      passkey: state.passkey,
      passkey_login: state.passkey && p.passkey,
      email_link: p.email_link && !mailMissing(),
      providers: p.sso ? state.idps.map((x) => ({ id: x.id, name: x.name })) : [],
    });
  }),

  http.get(`${API}/instance/login`, () => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    return HttpResponse.json(loginSettings());
  }),

  http.put(`${API}/instance/login`, async ({ request }) => {
    const u = requireInstanceAdmin();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    const { version, ...next } = (await request.json()) as UpdateLoginSettingsInputBody;
    const domains = next.allowed_domains.map((d) => d.trim().replace(/^@/, '').toLowerCase());
    const wrong = domains.flatMap((d, i) =>
      /^([a-z0-9-]+\.)+[a-z0-9-]+$/.test(d)
        ? []
        : [{ location: `body.allowed_domains[${i}]`, code: 'invalid_domain' }],
    );
    if (wrong.length) return invalid(wrong);
    if (!next.password && !next.sso && !next.passkey && !next.email_link)
      return problem(409, 'login_method_required');
    const refused = staleAnswer(version, loginSettings().version);
    if (refused) return refused;
    if (next.email_link && !state.policy.email_link && mailMissing())
      return problem(409, 'mail_not_configured');
    state.policy = { ...next, allowed_domains: [...new Set(domains)].sort() };
    record(u.username, 'instance.login_update', 'instance', 'login', { ...state.policy });
    return HttpResponse.json(loginSettings());
  }),

  // Login through a provider ----------------------------------------------------
  http.post(`${API}/auth/oidc/reauth`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const body = (await request.json()) as SsoReauthInputBody;
    const bound = identitiesOf(u);
    const idp = idpById((body.provider ? bound.find((i) => i.id === body.provider) : bound[0])?.id);
    if (!idp) return problem(409, 'conflict');
    return startAt(idp, body.redirect, { id: u.id, mode: 'reauth' });
  }),

  http.post(`${API}/me/identities/:provider/start`, async ({ params, request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    if (!state.policy.sso) return problem(403, 'login_method_disabled');
    const idp = idpById(params.provider);
    if (!idp) return problem(404, 'not_found');
    if (identitiesOf(u).some((i) => i.id === idp.id)) return problem(409, 'identity_bound');
    const body = (await request.json()) as SsoStartInputBody;
    return startAt(idp, body.redirect, { id: u.id, mode: 'bind' });
  }),

  http.delete(`${API}/me/identities/:provider`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    const idp = idpById(params.provider);
    if (!idp || !identitiesOf(u).some((i) => i.id === idp.id)) return problem(404, 'not_found');
    if (!hasLogin(u, { idp: idp.id })) return problem(409, 'last_login_method');
    state.identities = state.identities.filter((i) => i.userId !== u.id || i.idpId !== idp.id);
    record(u.username, 'identity.unbind', 'user', u.username, { idp: idp.name });
    return noContent();
  }),

  http.post(`${API}/auth/oidc/callback`, async ({ request }) => {
    const body = (await request.json()) as SsoCallbackInputBody;
    const pending = state.pending[body.state];
    delete state.pending[body.state];
    const idp = idpById(pending?.provider);
    if (!pending || pending.code !== body.code || !idp) return problem(400, 'sso_state_invalid');

    if (pending.user) {
      const s = sessionUser();
      if (!s || s.pending || s.user.id !== pending.user.id) return problem(401, 'unauthenticated');
      const binding = pending.user.mode === 'bind';
      if (binding) {
        bind(s.user, idp);
        record(s.user.username, 'identity.bind', 'user', s.user.username, { idp: idp.name });
      } else markVerified();
      return HttpResponse.json<SsoCallbackOutputBody>({
        mfa_required: false,
        mfa_methods: [],
        username: s.user.username,
        redirect: pending.redirect,
        reauth: !binding,
        bound: binding,
      });
    }

    if (!state.policy.sso) return problem(403, 'login_method_disabled');
    const refuse = (code: string, reason: string) => {
      record(idp.name, 'auth.login_failed', 'idp', idp.name, { reason });
      return problem(403, code);
    };
    let identity = state.identities.find((i) => i.idpId === idp.id);
    const user = identity
      ? db.users.find((u) => u.id === identity?.userId)
      : db.users.find((u) => u.email && !u.password && !identitiesOf(u).length);
    if (!user) return refuse('sso_no_account', 'no_account');
    if (account(user).disabled) return refuse('account_disabled', 'disabled');
    identity ??= bind(user, idp);
    identity.lastUsedAt = new Date().toISOString();
    return HttpResponse.json<SsoCallbackOutputBody>({ ...logIn(user), redirect: pending.redirect });
  }),

  http.post(`${API}/auth/oidc/:provider/start`, async ({ params, request }) => {
    if (!state.policy.sso) return problem(403, 'login_method_disabled');
    const idp = idpById(params.provider);
    if (!idp) return problem(404, 'not_found');
    const body = (await request.json()) as SsoStartInputBody;
    return startAt(idp, body.redirect);
  }),

  // Login by a mailed link --------------------------------------------------------
  http.post(`${API}/auth/email`, async ({ request }) => {
    if (!state.policy.email_link || mailMissing()) return problem(403, 'login_method_disabled');
    const body = (await request.json()) as { email: string; redirect?: string };
    const email = body.email.trim().toLowerCase();
    if (!isEmail(email)) return invalid([{ location: 'body.email', code: 'invalid_email' }]);
    if (email in state.links) return problem(429, 'rate_limited');
    state.links[email] = localPath(body.redirect);
    return noContent();
  }),

  http.post(`${API}/auth/email/login`, async ({ request }) => {
    const { token } = (await request.json()) as { token: string };
    const user = db.users.find((u) => u.email?.toLowerCase() === token && (u.emailVerified || !hasLogin(u)));
    if (!(token in state.links) || !user || account(user).disabled || !state.policy.email_link)
      return problem(401, 'login_link_invalid');
    const redirect = state.links[token];
    delete state.links[token];
    user.emailVerified = true;
    return HttpResponse.json<EmailLoginOutputBody>({ ...logIn(user), redirect });
  }),

  // Login by Passkey alone ----------------------------------------------------------
  http.post(`${API}/auth/passkey/start`, () => {
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    if (!state.policy.passkey) return problem(403, 'login_method_disabled');
    const challenge = randomToken();
    state.challenges.only = challenge;
    return HttpResponse.json({
      options: { challenge, timeout: 300_000, rpId: rpId(), userVerification: 'required' },
    });
  }),

  http.post(`${API}/auth/passkey`, async ({ request }) => {
    if (!state.policy.passkey) return problem(403, 'login_method_disabled');
    const answer = ((await request.json()) as PasskeyAssertionInputBody).credential;
    const challenge = state.challenges.only;
    delete state.challenges.only;
    if (!challenge) return problem(409, 'challenge_expired');
    const id = credentialId(answer);
    const user = db.users.find((u) => state.passkeys[u.id]?.some((p) => p.credentialId === id));
    const cd = clientData(answer);
    if (!user || account(user).disabled || cd?.type !== 'webauthn.get' || cd.challenge !== challenge)
      return problem(401, 'invalid_passkey');
    for (const p of state.passkeys[user.id] ?? [])
      if (p.credentialId === id) p.lastUsedAt = new Date().toISOString();
    localStorage.setItem(SESSION_KEY, user.username);
    markVerified();
    record(user.username, 'auth.login', 'user', user.username);
    return noContent();
  }),

  // Passkeys at login and reauth ------------------------------------------------
  http.post(`${API}/auth/login/passkey/start`, () => {
    const s = sessionUser();
    if (!s) return problem(401, 'unauthenticated');
    if (!s.pending) return problem(409, 'conflict');
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    if (!state.passkeys[s.user.id]?.length) return problem(409, 'conflict');
    return HttpResponse.json(requestOptions(s.user, 'login'));
  }),

  http.post(`${API}/auth/login/passkey`, async ({ request }) => {
    const s = sessionUser();
    if (!s) return problem(401, 'unauthenticated');
    if (!s.pending) return problem(409, 'conflict');
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    const body = (await request.json()) as PasskeyAssertionInputBody;
    const refused = checkPasskeyAnswer(s.user, 'login', body.credential);
    if (refused) return refused;
    localStorage.setItem(SESSION_KEY, s.user.username);
    markVerified();
    record(s.user.username, 'auth.login', 'user', s.user.username);
    return noContent();
  }),

  http.post(`${API}/auth/reauth/passkey/start`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    if (!state.passkeys[u.id]?.length) return problem(409, 'conflict');
    return HttpResponse.json(requestOptions(u, 'reauth'));
  }),

  // The caller's Passkeys -------------------------------------------------------
  http.get(`${API}/me/passkeys`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const passkeys = [...(state.passkeys[u.id] ?? [])]
      .sort((a, b) => a.createdAt.localeCompare(b.createdAt))
      .map(passkeyView);
    return HttpResponse.json({ passkeys });
  }),

  http.post(`${API}/me/passkeys/start`, () => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    const bound = state.passkeys[u.id] ?? [];
    if (bound.length >= MAX_PASSKEYS) return problem(409, 'passkey_limit');
    const challenge = randomToken();
    state.challenges[`reg:${u.id}`] = challenge;
    return HttpResponse.json({
      options: {
        rp: { name: 'EnvArk', id: rpId() },
        user: {
          id: toB64url(new TextEncoder().encode(u.id)),
          name: u.username,
          displayName: u.displayName || u.username,
        },
        challenge,
        pubKeyCredParams: [
          { type: 'public-key', alg: -7 },
          { type: 'public-key', alg: -257 },
        ],
        timeout: 300_000,
        excludeCredentials: bound.map((p) => ({ type: 'public-key', id: p.credentialId })),
        authenticatorSelection: {
          residentKey: 'required',
          requireResidentKey: true,
          userVerification: 'preferred',
        },
        attestation: 'none',
      },
    });
  }),

  http.post(`${API}/me/passkeys`, async ({ request }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    if (!state.passkey) return problem(409, 'passkey_unavailable');
    const body = (await request.json()) as CreatePasskeyInputBody;
    const name = body.name.trim();
    if (!name || [...name].length > 64) return invalid([{ location: 'body.name', code: 'invalid_name' }]);
    const challenge = state.challenges[`reg:${u.id}`];
    delete state.challenges[`reg:${u.id}`];
    if (!challenge) return problem(409, 'challenge_expired');
    if ((state.passkeys[u.id] ?? []).length >= MAX_PASSKEYS) return problem(409, 'passkey_limit');
    const cd = clientData(body.credential);
    const id = credentialId(body.credential);
    if (!id || cd?.type !== 'webauthn.create' || cd.challenge !== challenge)
      return invalid([{ location: 'body.credential', code: 'invalid_passkey' }]);
    const taken = Object.values(state.passkeys).some((list) => list.some((p) => p.credentialId === id));
    if (taken) return invalid([{ location: 'body.credential', code: 'invalid_passkey' }]);
    const pk = addPasskey(u.id, id, name);
    record(u.username, 'passkey.create', 'user', u.username, { name });
    return HttpResponse.json(passkeyView(pk), { status: 201 });
  }),

  http.delete(`${API}/me/passkeys/:id`, ({ params }) => {
    const u = requireUser();
    if (u instanceof Response) return u;
    const stale = requireRecentAuth();
    if (stale) return stale;
    const list = state.passkeys[u.id] ?? [];
    if (!list.some((p) => p.id === params.id)) return problem(404, 'not_found');
    state.passkeys[u.id] = list.filter((p) => p.id !== params.id);
    record(u.username, 'passkey.delete', 'user', u.username);
    return noContent();
  }),
];
