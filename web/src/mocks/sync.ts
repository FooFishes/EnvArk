/**
 * Mock API of 同步与轮换 › 同步目标. Follows the server's rules
 * (internal/providers/extsync): the 同步目标 settings item, reading every key
 * in scope to add or change a target, per-platform settings, unique names,
 * the same error codes, and runs that finish in the background.
 *
 * A target whose settings contain "unreachable", "denied" or "missing" fails
 * the connection test and its runs with the matching reason. One whose
 * settings contain "skip" leaves a key out of every run.
 */
import { delay, HttpResponse, http } from 'msw';
import type {
  FieldError,
  Problem,
  SyncSettings,
  SyncTarget,
  SyncTargetBody,
  TestSyncTargetInputBody,
  UpdateSyncTargetInputBody,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { mockRepository } from './github';
import { db } from './handlers';
import { account, can } from './membersDb';
import { staleAnswer, versionOf } from './version';

const API = '/api/v1/orgs/:org/sync/targets';
const SESSION_KEY = 'envark.mock.session';
const ITEM = 'sync.targets';
const HOUR = 3_600_000;
/** How long a run takes in the mock. */
const RUN_MS = 1500;

type Provider = SyncTarget['provider'];

interface MTarget extends Omit<SyncTarget, 'version'> {
  credential: string;
  /** Keys pushed, so deleting the target can remove them. */
  pushed: string[];
}

interface SyncState {
  targets: MTarget[];
  timers: ReturnType<typeof setTimeout>[];
}

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

function seed(): SyncState {
  const base = { created_by: 'alice', has_credential: true, skipped: [], credential: 'token' };
  const targets: MTarget[] = [
    {
      ...base,
      id: newId(),
      name: 'payment-github',
      provider: 'github',
      project: 'payment-api',
      environment: 'prod',
      folder: '/',
      settings: { github: { repository: 'acme/payment-api', environment: 'production' } },
      location: 'acme/payment-api (production)',
      status: 'success',
      last_run_at: ago(2 * HOUR),
      created_at: ago(30 * 24 * HOUR),
      pushed: ['STRIPE_SECRET_KEY', 'SENTRY_DSN', 'APPLE_PAY_CERT'],
    },
    {
      ...base,
      id: newId(),
      name: 'ci-jenkins',
      provider: 'jenkins',
      project: 'web-app',
      environment: 'prod',
      folder: '/',
      settings: { jenkins: { url: 'https://ci.acme.internal', folder: 'web' } },
      location: 'https://ci.acme.internal (web)',
      status: 'failure',
      error_code: 'platform_denied',
      error: 'HTTP 401: Invalid password/token for user: envark-bot',
      last_run_at: ago(20 * 60_000),
      next_run_at: new Date(Date.now() + 40 * 60_000).toISOString(),
      created_at: ago(12 * 24 * HOUR),
      pushed: [],
    },
    {
      ...base,
      id: newId(),
      name: 'edge-worker',
      provider: 'cloudflare',
      project: 'shared',
      environment: 'prod',
      folder: '/ai',
      settings: { cloudflare: { account_id: '0123456789abcdef0123456789abcdef', script: 'edge-gateway' } },
      location: 'edge-gateway',
      status: 'success',
      last_run_at: ago(26 * HOUR),
      created_at: ago(6 * 24 * HOUR),
      pushed: ['OPENAI_API_KEY'],
    },
  ];
  return { targets, timers: [] };
}

let state = seed();

export function resetSync() {
  for (const t of state.timers) clearTimeout(t);
  state = seed();
}

/** Names of the targets bound to a project, or to one environment of it. */
export function boundTargets(project: string, env?: string): string[] {
  return state.targets
    .filter((t) => t.project === project && (env === undefined || t.environment === env))
    .map((t) => t.name)
    .sort();
}

function problem(status: number, code: string, fields: FieldError[] = [], detail?: string) {
  const body: Problem = { status, code, title: code, detail, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const field = (location: string, code: string): FieldError => ({ location, code });
const noContent = () => new HttpResponse(null, { status: 204 });

/** The caller when they hold the level on 同步目标, else an error answer. */
function allow(org: unknown, want: 'view' | 'edit'): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  if (!raw) return problem(401, 'unauthenticated');
  if (raw.startsWith('pending:')) return problem(401, 'mfa_required');
  const u = db.users.find((x) => x.username === raw);
  if (!u || account(u).disabled) return problem(401, 'unauthenticated');
  if (org !== db.org.slug) return problem(404, 'not_found');
  return can(u, ITEM, want) ? u : problem(403, 'forbidden');
}

/** Whether the user may read every key of a project (the mock has no finer grants). */
function readsProject(u: MUser, project: string) {
  if (u.role === 'org_admin') return true;
  return u.role === 'member' && db.memberAccess[project] !== undefined;
}

const namePattern = /^[A-Za-z0-9._-]{1,64}$/;
const repoPattern = /^[A-Za-z0-9-]{1,39}\/[A-Za-z0-9._-]{1,100}$/;
const accountPattern = /^[0-9a-fA-F]{32}$/;
const scriptPattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

function isURL(raw: string | undefined) {
  try {
    const u = new URL(raw ?? '');
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.host !== '';
  } catch {
    return false;
  }
}

/** Field errors of the settings of a provider, like the server's. */
function settingsProblems(provider: Provider, s: SyncSettings): FieldError[] {
  const at = (f: string) => `body.settings.${provider}.${f}`;
  switch (provider) {
    case 'github': {
      if (!s.github) return [field(`body.settings.${provider}`, 'required')];
      if (s.github.auth === 'app')
        return mockRepository(s.github.repository_id)
          ? []
          : [field(at('repository'), 'github_repository_not_connected')];
      const out: FieldError[] = [];
      if (!repoPattern.test(s.github.repository.trim())) out.push(field(at('repository'), 'invalid_setting'));
      if (s.github.api_url && !isURL(s.github.api_url)) out.push(field(at('api_url'), 'invalid_setting'));
      return out;
    }
    case 'jenkins': {
      if (!s.jenkins) return [field(`body.settings.${provider}`, 'required')];
      return isURL(s.jenkins.url.trim()) ? [] : [field(at('url'), 'invalid_setting')];
    }
    case 'cloudflare': {
      if (!s.cloudflare) return [field(`body.settings.${provider}`, 'required')];
      const out: FieldError[] = [];
      if (!accountPattern.test(s.cloudflare.account_id.trim()))
        out.push(field(at('account_id'), 'invalid_setting'));
      if (!scriptPattern.test(s.cloudflare.script.trim())) out.push(field(at('script'), 'invalid_setting'));
      return out;
    }
  }
}

/** Only the settings of the provider, trimmed, as the server stores them. */
function normalize(provider: Provider, s: SyncSettings): SyncSettings {
  switch (provider) {
    case 'github': {
      const g = s.github ?? { repository: '' };
      if (g.auth === 'app')
        return {
          github: {
            auth: 'app',
            repository_id: g.repository_id,
            repository: mockRepository(g.repository_id)?.name ?? '',
            environment: g.environment?.trim() || undefined,
          },
        };
      return {
        github: {
          repository: g.repository.trim(),
          environment: g.environment?.trim() || undefined,
          api_url: g.api_url?.trim().replace(/\/+$/, '') || undefined,
        },
      };
    }
    case 'jenkins': {
      const j = s.jenkins ?? { url: '' };
      return {
        jenkins: {
          url: j.url.trim().replace(/\/+$/, ''),
          folder: j.folder?.trim().replace(/^\/+|\/+$/g, '') || undefined,
        },
      };
    }
    case 'cloudflare': {
      const c = s.cloudflare ?? { account_id: '', script: '' };
      return { cloudflare: { account_id: c.account_id.trim().toLowerCase(), script: c.script.trim() } };
    }
  }
}

function describe(provider: Provider, s: SyncSettings): string {
  if (provider === 'github' && s.github)
    return s.github.environment ? `${s.github.repository} (${s.github.environment})` : s.github.repository;
  if (provider === 'jenkins' && s.jenkins)
    return s.jenkins.folder ? `${s.jenkins.url} (${s.jenkins.folder})` : s.jenkins.url;
  return s.cloudflare?.script ?? '';
}

const usesApp = (s: SyncSettings) => s.github?.auth === 'app';

/** How many targets push through the GitHub App, to one repository or to any. */
export function appTargets(repository?: number): number {
  return state.targets.filter(
    (t) =>
      usesApp(t.settings) && (repository === undefined || t.settings.github?.repository_id === repository),
  ).length;
}

/** The reason a target fails, from the keywords in its settings. */
function failure(s: SyncSettings): string | null {
  const text = JSON.stringify(s);
  if (text.includes('unreachable')) return 'platform_unreachable';
  if (text.includes('denied')) return 'platform_denied';
  if (text.includes('missing')) return 'platform_not_found';
  return null;
}

const answers: Record<string, string> = {
  platform_unreachable: 'dial tcp: connection refused',
  platform_denied: 'HTTP 401: Bad credentials',
  platform_not_found: 'HTTP 404: Not Found',
};

/** Keys of the target's scope, as the worker would push them. */
function scopeKeys(t: MTarget) {
  const p = db.projects.find((x) => x.name === t.project);
  const e = p && db.envs.find((x) => x.projectId === p.id && x.name === t.environment);
  if (!e) return [];
  const inside = (f: string) => t.folder === '/' || f === t.folder || f.startsWith(`${t.folder}/`);
  return db.keys.filter((k) => k.envId === e.id && !k.deleted && inside(k.folder));
}

/** Finishes a run after a moment, as the background worker would. */
function scheduleRun(t: MTarget) {
  t.next_run_at = new Date().toISOString();
  const timer = setTimeout(() => {
    const live = state.targets.find((x) => x.id === t.id);
    if (!live) return;
    live.last_run_at = new Date().toISOString();
    const reason = failure(live.settings);
    if (reason) {
      live.status = 'failure';
      live.error_code = reason;
      live.error = answers[reason];
      live.skipped = [];
      live.next_run_at = new Date(Date.now() + 60_000).toISOString();
      return;
    }
    const keys = scopeKeys(live);
    live.pushed = keys.map((k) => k.key);
    live.next_run_at = undefined;
    live.error = undefined;
    if (JSON.stringify(live.settings).includes('skip') && keys[0]) {
      live.status = 'failure';
      live.error_code = 'keys_skipped';
      live.skipped = [{ folder: keys[0].folder, key: keys[0].key, reason: 'value_too_large' }];
    } else {
      live.status = 'success';
      live.error_code = undefined;
      live.skipped = [];
    }
  }, RUN_MS);
  state.timers.push(timer);
}

/** Like the server: the credential is never shown, and an empty one keeps what is stored. */
const targetVersion = (t: MTarget) => versionOf(t.name, t.settings);
const view = (m: MTarget): SyncTarget => {
  const { credential: _, pushed: __, ...t } = m;
  return { ...t, version: targetVersion(m) };
};
const find = (id: unknown) => state.targets.find((t) => t.id === id);

export const syncHandlers = [
  http.get(API, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const targets = [...state.targets]
      .sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()))
      .map(view);
    return HttpResponse.json({ targets });
  }),

  http.post(`${API}/test`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const body = (await request.json()) as TestSyncTargetInputBody;
    const bad = settingsProblems(body.provider, body.settings);
    if (bad.length) return problem(422, 'validation_failed', bad);
    if (!usesApp(body.settings) && !body.credential && !(body.id && find(body.id)?.credential))
      return problem(422, 'validation_failed', [field('body.credential', 'required')]);
    await delay(500);
    const reason = failure(body.settings);
    if (reason) return problem(422, reason, [], answers[reason]);
    return noContent();
  }),

  http.post(API, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const b = (await request.json()) as SyncTargetBody;
    const name = b.name.trim();
    const fields: FieldError[] = [];
    if (!namePattern.test(name)) fields.push(field('body.name', 'invalid_target_name'));
    fields.push(...settingsProblems(b.provider, b.settings));
    if (!usesApp(b.settings) && !b.credential?.trim()) fields.push(field('body.credential', 'required'));
    if (fields.length) return problem(422, 'validation_failed', fields);
    const p = db.projects.find((x) => x.name === b.project);
    if (!p) return problem(422, 'validation_failed', [field('body.project', 'scope_not_found')]);
    const e = db.envs.find((x) => x.projectId === p.id && x.name === b.environment);
    if (!e) return problem(422, 'validation_failed', [field('body.environment', 'scope_not_found')]);
    const folder = b.folder || '/';
    if (!e.folders.has(folder))
      return problem(422, 'validation_failed', [field('body.folder', 'scope_not_found')]);
    if (!readsProject(u, p.name)) return problem(403, 'scope_not_readable');
    if (state.targets.some((t) => t.name.toLowerCase() === name.toLowerCase()))
      return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    const settings = normalize(b.provider, b.settings);
    const t: MTarget = {
      id: newId(),
      name,
      provider: b.provider,
      project: p.name,
      environment: e.name,
      folder,
      settings,
      location: describe(b.provider, settings),
      has_credential: !usesApp(settings),
      status: 'pending',
      skipped: [],
      created_by: u.username,
      created_at: new Date().toISOString(),
      credential: usesApp(settings) ? '' : (b.credential?.trim() ?? ''),
      pushed: [],
    };
    state.targets.push(t);
    scheduleRun(t);
    return HttpResponse.json(view(t), { status: 201 });
  }),

  http.get(`${API}/:id`, ({ params }) => {
    const u = allow(params.org, 'view');
    if (u instanceof Response) return u;
    const t = find(params.id);
    return t ? HttpResponse.json(view(t)) : problem(404, 'not_found');
  }),

  http.patch(`${API}/:id`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const t = find(params.id);
    if (!t) return problem(404, 'not_found');
    const b = (await request.json()) as UpdateSyncTargetInputBody;
    const refused = staleAnswer(b.version, targetVersion(t));
    if (refused) return refused;
    const name = b.name.trim();
    const fields: FieldError[] = [];
    if (!namePattern.test(name)) fields.push(field('body.name', 'invalid_target_name'));
    fields.push(...settingsProblems(t.provider, b.settings));
    if (!usesApp(b.settings) && !t.credential && !b.credential?.trim())
      fields.push(field('body.credential', 'required'));
    if (fields.length) return problem(422, 'validation_failed', fields);
    if (!readsProject(u, t.project)) return problem(403, 'scope_not_readable');
    if (state.targets.some((x) => x.id !== t.id && x.name.toLowerCase() === name.toLowerCase()))
      return problem(409, 'name_taken', [field('body.name', 'name_taken')]);
    t.name = name;
    t.settings = normalize(t.provider, b.settings);
    t.location = describe(t.provider, t.settings);
    if (usesApp(t.settings)) t.credential = '';
    else if (b.credential?.trim()) t.credential = b.credential.trim();
    t.has_credential = t.credential !== '';
    scheduleRun(t);
    return HttpResponse.json(view(t));
  }),

  http.delete(`${API}/:id`, async ({ params, request }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const t = find(params.id);
    if (!t) return problem(404, 'not_found');
    if (new URL(request.url).searchParams.get('remove_pushed') === 'true') {
      await delay(400);
      const reason = failure(t.settings);
      if (reason) return problem(422, reason, [], answers[reason]);
    }
    state.targets = state.targets.filter((x) => x.id !== t.id);
    return noContent();
  }),

  http.post(`${API}/:id/run`, ({ params }) => {
    const u = allow(params.org, 'edit');
    if (u instanceof Response) return u;
    const t = find(params.id);
    if (!t) return problem(404, 'not_found');
    scheduleRun(t);
    return HttpResponse.json(view(t), { status: 202 });
  }),
];
