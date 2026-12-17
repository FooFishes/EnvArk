/**
 * Mock root key custody and unsealing. The mock is unsealed with automatic
 * custody unless a test seals it with sealMock.
 */
import { HttpResponse, http } from 'msw';
import type {
  ConfirmRotationInputBody,
  FieldError,
  Problem,
  RootKey,
  RotationOutputBody,
  SwitchInputBody,
  SwitchOutputBody,
  UnsealInputBody,
  UnsealLoginInputBody,
  UnsealStatus,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { db, requireRecentAuth } from './handlers';
import { account } from './membersDb';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';

interface State {
  custody: 'auto' | 'manual';
  source: RootKey['source'];
  shares: number;
  threshold: number;
  sealed: boolean;
  key: string;
  /** Shares handed out by the last switch to shares. */
  issued: string[];
  provided: string[];
  pending: Map<string, { custody: 'auto' | 'manual'; shares: number; threshold: number }>;
  /** Rotations handed out: the new key, or its shares. */
  rotations: Map<string, { by: string; key: string; shares: string[] }>;
  /** The deployment still sets the key replaced by a rotation. */
  deployStale: boolean;
  /** The instance administrator signed in to the unseal page. */
  unsealAdmin: string;
}

function fresh(): State {
  return {
    custody: 'auto',
    source: 'env',
    shares: 0,
    threshold: 0,
    sealed: false,
    key: 'q3Zt8mWc1yYb0dE6P4uA7nR2kXvL9sJhF5gTiOaBcDe=',
    issued: [],
    provided: [],
    pending: new Map(),
    rotations: new Map(),
    deployStale: false,
    unsealAdmin: '',
  };
}

let st = fresh();

export function resetRootKey() {
  st = fresh();
}

/** Whether the mock server is sealed, for meta. */
export function mockSealed(): boolean {
  return st.sealed;
}

/** Seals the mock with manual custody; returns the key and shares that unseal it. */
export function sealMock(opts: { shares?: number; threshold?: number } = {}) {
  st.custody = 'manual';
  st.source = 'none';
  st.sealed = true;
  st.shares = opts.shares ?? 0;
  st.threshold = opts.threshold ?? 0;
  st.issued = Array.from({ length: st.shares }, (_, i) => shareText(i));
  st.provided = [];
  st.unsealAdmin = '';
  return { key: st.key, shares: st.issued };
}

function shareText(i: number, salt = 'K7QM'): string {
  const body = `S${i + 1}${salt.repeat(13)}`.slice(0, 53);
  return body.match(/.{1,4}/g)?.join('-') ?? body;
}

const norm = (s: string) => s.replace(/[\s-]/g, '').toUpperCase();

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const invalid = (location: string, code: string) =>
  problem(422, 'validation_failed', [{ location, code, message: code }]);

function admin(): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (!u.instanceAdmin) return problem(403, 'forbidden');
  return u;
}

function status(): UnsealStatus {
  return st.sealed
    ? {
        sealed: true,
        threshold: st.threshold,
        provided: st.provided.length,
        admin: st.unsealAdmin || undefined,
      }
    : { sealed: false, threshold: 0, provided: 0 };
}

function view(): RootKey {
  return {
    custody: st.custody,
    source: st.source,
    fingerprint: 'SHA256:9c41 7ad2 03fe 6b18',
    shares: st.custody === 'manual' ? st.shares : 0,
    threshold: st.custody === 'manual' ? st.threshold : 0,
    deploy_stale: st.custody === 'auto' && st.deployStale,
  };
}

function record(
  actor: string,
  action: string,
  detail: Record<string, unknown>,
  result: 'success' | 'failure' = 'success',
) {
  db.audit.unshift({
    id: newId(),
    at: new Date().toISOString(),
    actorType: actor === 'system' ? 'system' : 'user',
    actor,
    action,
    resourceType: 'instance',
    resource: 'SHA256:9c41 7ad2 03fe 6b18',
    result,
    ip: '127.0.0.1',
    detail,
  });
}

export const rootKeyHandlers = [
  http.get(`${API}/unseal`, () => HttpResponse.json<UnsealStatus>(status())),
  http.post(`${API}/unseal/login`, async ({ request }) => {
    const b = (await request.json()) as UnsealLoginInputBody;
    if (!st.sealed) return problem(409, 'not_sealed');
    const u = db.users.find((x) => x.username === b.username.trim());
    if (!u?.password || u.password !== b.password || account(u).disabled || !u.instanceAdmin) {
      record(b.username.trim(), 'instance.unseal', { method: 'login' }, 'failure');
      return problem(401, 'invalid_credentials');
    }
    st.unsealAdmin = u.username;
    return HttpResponse.json<UnsealStatus>(status());
  }),
  http.delete(`${API}/unseal`, () => {
    if (!st.unsealAdmin) return problem(401, 'unseal_login_required');
    st.provided = [];
    return HttpResponse.json<UnsealStatus>(status());
  }),
  http.post(`${API}/unseal`, async ({ request }) => {
    const b = (await request.json()) as UnsealInputBody;
    const key = b.key?.trim() ?? '';
    const share = b.share?.trim() ?? '';
    if (!st.sealed) return problem(409, 'not_sealed');
    if (!st.unsealAdmin) return problem(401, 'unseal_login_required');
    if (!key === !share) return invalid('body.key', 'key_or_share');
    if (key) {
      if (key.length < 40) {
        record(st.unsealAdmin, 'instance.unseal', { method: 'key' }, 'failure');
        return invalid('body.key', 'invalid_root_key');
      }
      if (key !== st.key) {
        record(st.unsealAdmin, 'instance.unseal', { method: 'key' }, 'failure');
        return invalid('body.key', 'wrong_root_key');
      }
      st.sealed = false;
      record(st.unsealAdmin, 'instance.unseal', { method: 'key' });
      return HttpResponse.json<UnsealStatus>(status());
    }
    if (st.threshold === 0) return invalid('body.share', 'shares_off');
    if (norm(share).length !== 53) {
      record(st.unsealAdmin, 'instance.unseal', { method: 'shares' }, 'failure');
      return invalid('body.share', 'invalid_share');
    }
    if (st.provided.some((p) => norm(p) === norm(share))) return invalid('body.share', 'share_duplicate');
    st.provided.push(share);
    if (st.provided.length < st.threshold) return HttpResponse.json<UnsealStatus>(status());
    const good = st.provided.every((p) => st.issued.some((i) => norm(i) === norm(p)));
    st.provided = [];
    if (!good) {
      record(st.unsealAdmin, 'instance.unseal', { method: 'shares' }, 'failure');
      return invalid('body.share', 'wrong_root_key');
    }
    st.sealed = false;
    record(st.unsealAdmin, 'instance.unseal', { method: 'shares' });
    return HttpResponse.json<UnsealStatus>(status());
  }),

  http.get(`${API}/instance/root-key`, () => {
    const u = admin();
    if (u instanceof Response) return u;
    return HttpResponse.json<RootKey>(view());
  }),
  http.post(`${API}/instance/root-key/switch`, async ({ request }) => {
    const u = admin();
    if (u instanceof Response) return u;
    const reauth = requireRecentAuth();
    if (reauth) return reauth;
    const b = (await request.json()) as SwitchInputBody;
    if (b.custody === st.custody) return problem(409, 'custody_unchanged');
    const n = b.shares ?? 0;
    const k = b.threshold ?? 0;
    if (n !== 0 && (n < 2 || n > 10)) return invalid('body.shares', 'invalid_shares');
    if (n !== 0 && (k < 2 || k > n)) return invalid('body.threshold', 'invalid_shares');
    const id = newId();
    st.pending.set(id, { custody: b.custody, shares: n, threshold: k });
    const out: SwitchOutputBody = { switch_id: id };
    if (n > 0) {
      st.issued = Array.from({ length: n }, (_, i) => shareText(i));
      out.shares = st.issued;
    } else {
      out.root_key = st.key;
    }
    return HttpResponse.json(out);
  }),
  http.post(`${API}/instance/root-key/switch/:id`, ({ params }) => {
    const u = admin();
    if (u instanceof Response) return u;
    const p = st.pending.get(String(params.id));
    st.pending.delete(String(params.id));
    if (!p) return problem(409, 'switch_expired');
    st.custody = p.custody;
    st.shares = p.shares;
    st.threshold = p.threshold;
    // The running server keeps where it read the key from at start.
    record(u.username, 'instance.custody', {
      custody: p.custody,
      ...(p.shares > 0 ? { shares: p.shares, threshold: p.threshold } : {}),
    });
    return HttpResponse.json<RootKey>(view());
  }),
  http.post(`${API}/instance/root-key/rotation`, () => {
    const u = admin();
    if (u instanceof Response) return u;
    const reauth = requireRecentAuth();
    if (reauth) return reauth;
    const id = newId();
    const key = `${`r${id.replace(/-/g, '')}`.padEnd(43, 'R').slice(0, 43)}=`;
    const shares =
      st.custody === 'manual' && st.shares > 0
        ? Array.from({ length: st.shares }, (_, i) => shareText(i, id.slice(0, 4).toUpperCase()))
        : [];
    st.rotations.set(id, { by: u.username, key, shares });
    const out: RotationOutputBody = {
      rotation_id: id,
      kit_file_name: 'envark-recovery-kit.txt',
      kit: `EnvArk 急救恢复卡\n\n实例指纹      SHA256:9c41 7ad2 03fe 6b18\n根密钥恢复码  ${id}\n`,
    };
    if (shares.length > 0) {
      out.shares = shares;
      out.threshold = st.threshold;
    } else {
      out.root_key = key;
    }
    return HttpResponse.json(out);
  }),
  http.post(`${API}/instance/root-key/rotation/:id`, async ({ params, request }) => {
    const u = admin();
    if (u instanceof Response) return u;
    const r = st.rotations.get(String(params.id));
    if (!r || r.by !== u.username) return problem(409, 'rotation_expired');
    const b = (await request.json()) as ConfirmRotationInputBody;
    const given = b.shares ?? [];
    const ok =
      r.shares.length > 0
        ? given.length >= st.threshold && given.every((g) => r.shares.some((s) => norm(s) === norm(g)))
        : b.root_key?.trim() === r.key;
    if (!ok) return invalid('body', 'rotation_key_mismatch');
    st.rotations.delete(String(params.id));
    st.key = r.key;
    if (r.shares.length > 0) st.issued = r.shares;
    st.deployStale = st.custody === 'auto' && st.source !== 'none';
    record(u.username, 'instance.root_key_rotate', { custody: st.custody });
    return HttpResponse.json<RootKey>(view());
  }),
];
