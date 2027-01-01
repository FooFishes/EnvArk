/**
 * Mock API of the GitHub App (internal/providers/githubapp). GitHub itself is
 * skipped: starting an authorization leads straight to where GitHub would
 * return. Set localStorage `envark.mock.github` to `on` for an instance that
 * has the app from the start, or open /github/registered?state=mock&code=mock.
 */
import { HttpResponse, http } from 'msw';
import type {
  ConnectGitHubInputBody,
  FieldError,
  GitHubApp,
  GitHubRepository,
  Problem,
  StartGitHubAppInputBody,
} from '@/api/gen/types.gen';
import type { MUser } from './db';
import { audit, db } from './handlers';
import { account, can } from './membersDb';
import { appTargets } from './sync';

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';

const offered = [
  { id: 501, name: 'acme/payment-api', private: true },
  { id: 502, name: 'acme/web-app', private: true },
  { id: 503, name: 'acme/docs', private: false },
];

interface GitHubState {
  app?: Omit<GitHubApp, 'target_count'>;
  repos: Omit<GitHubRepository, 'target_count'>[];
  wantsPublic: boolean;
}

const makeApp = (by: string, open: boolean) => ({
  name: 'EnvArk acme',
  owner: 'acme',
  url: 'https://github.com/apps/envark-acme',
  public: open,
  created_by: by,
  created_at: new Date().toISOString(),
});

const connected = (id: number, by: string) => {
  const r = offered.find((x) => x.id === id);
  return r && { ...r, connected_by: by, connected_at: new Date().toISOString() };
};

function seed(): GitHubState {
  if (globalThis.localStorage?.getItem('envark.mock.github') !== 'on')
    return { repos: [], wantsPublic: false };
  const repo = connected(501, 'alice');
  return { app: makeApp('alice', false), repos: repo ? [repo] : [], wantsPublic: false };
}

let state: GitHubState | undefined;
const now = () => {
  state ??= seed();
  return state;
};

export function resetGitHub() {
  state = undefined;
}

export const mockRepository = (id: number | undefined) => now().repos.find((r) => r.id === id);

function problem(status: number, code: string, fields: FieldError[] = []) {
  const body: Problem = { status, code, title: code, errors: fields };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const noContent = () => new HttpResponse(null, { status: 204 });

function caller(): MUser | Response {
  const raw = globalThis.localStorage?.getItem(SESSION_KEY);
  const u = db.users.find((x) => x.username === raw);
  return u && !account(u).disabled ? u : problem(401, 'unauthenticated');
}

function admin(): MUser | Response {
  const u = caller();
  return u instanceof Response || u.instanceAdmin ? u : problem(403, 'forbidden');
}

function member(org: unknown, want: 'view' | 'edit'): MUser | Response {
  const u = caller();
  if (u instanceof Response) return u;
  if (org !== db.org.slug) return problem(404, 'not_found');
  return can(u, 'sync.targets', want) ? u : problem(403, 'forbidden');
}

const appBody = () => {
  const { app } = now();
  return { app: app && { ...app, target_count: appTargets() } };
};

export const githubHandlers = [
  http.get(`${API}/instance/github-app`, () => {
    const u = admin();
    return u instanceof Response ? u : HttpResponse.json(appBody());
  }),

  http.post(`${API}/instance/github-app/registration`, async ({ request }) => {
    const u = admin();
    if (u instanceof Response) return u;
    if (now().app) return problem(409, 'github_app_exists');
    const b = (await request.json()) as StartGitHubAppInputBody;
    now().wantsPublic = b.public;
    return HttpResponse.json({
      url: `https://github.com${b.organization ? `/organizations/${b.organization}` : ''}/settings/apps/new?state=mock`,
      manifest: JSON.stringify({ name: 'EnvArk acme', public: b.public }),
    });
  }),

  http.post(`${API}/instance/github-app`, async ({ request }) => {
    const u = admin();
    if (u instanceof Response) return u;
    const b = (await request.json()) as { state: string };
    if (b.state !== 'mock') return problem(409, 'github_state_invalid');
    if (now().app) return problem(409, 'github_app_exists');
    now().app = makeApp(u.username, now().wantsPublic);
    audit(u.username, 'github.app_create', 'github_app', 'EnvArk acme');
    return HttpResponse.json(appBody(), { status: 201 });
  }),

  http.delete(`${API}/instance/github-app`, () => {
    const u = admin();
    if (u instanceof Response) return u;
    if (!now().app) return problem(404, 'not_found');
    if (appTargets() > 0) return problem(409, 'github_app_in_use');
    state = { repos: [], wantsPublic: false };
    return noContent();
  }),

  http.get(`${API}/orgs/:org/sync/github`, ({ params }) => {
    const u = member(params.org, 'view');
    if (u instanceof Response) return u;
    return HttpResponse.json({
      available: now().app !== undefined,
      repositories: now().repos.map((r) => ({ ...r, target_count: appTargets(r.id) })),
    });
  }),

  http.post(`${API}/orgs/:org/sync/github/authorization`, ({ params }) => {
    const u = member(params.org, 'edit');
    if (u instanceof Response) return u;
    if (!now().app) return problem(409, 'github_app_missing');
    return HttpResponse.json({ url: '/github/authorized?state=mock&code=mock' });
  }),

  http.post(`${API}/sync/github/authorization`, async ({ request }) => {
    const u = member(db.org.slug, 'edit');
    if (u instanceof Response) return u;
    const b = (await request.json()) as { state: string; code: string };
    if (b.state !== 'mock') return problem(409, 'github_state_invalid');
    return HttpResponse.json({
      org: db.org.slug,
      org_name: db.org.name,
      authorization: 'mock',
      install_url: '/github/installed?setup_action=install',
      repositories:
        b.code === 'none' ? [] : offered.map((r) => ({ ...r, connected: Boolean(mockRepository(r.id)) })),
    });
  }),

  http.post(`${API}/orgs/:org/sync/github/repositories`, async ({ params, request }) => {
    const u = member(params.org, 'edit');
    if (u instanceof Response) return u;
    const b = (await request.json()) as ConnectGitHubInputBody;
    if (b.authorization !== 'mock') return problem(409, 'github_state_invalid');
    for (const id of b.repositories ?? []) {
      const r = connected(id, u.username);
      if (r && !mockRepository(id)) now().repos.push(r);
    }
    return noContent();
  }),

  http.delete(`${API}/orgs/:org/sync/github/repositories/:id`, ({ params }) => {
    const u = member(params.org, 'edit');
    if (u instanceof Response) return u;
    const id = Number(params.id);
    if (!mockRepository(id)) return problem(404, 'not_found');
    if (appTargets(id) > 0) return problem(409, 'github_repository_in_use');
    now().repos = now().repos.filter((r) => r.id !== id);
    return noContent();
  }),
];
