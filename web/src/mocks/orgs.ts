import { HttpResponse, http, type PathParams } from 'msw';
import type {
  ApprovalSummaryOutputBody,
  CreateOrgInputBody,
  CreateProjectInputBody,
  EnvironmentViewBody,
  LinkInvitationOutputBody,
  MyInvitation,
  MyInvitationsOutputBody,
  OrgAccessOutputBody,
  OrgRef,
  Problem,
  Project,
  ProjectListBody,
  ProjectSummary,
} from '@/api/gen/types.gen';
import { type MUser, newId } from './db';
import { db } from './handlers';

/*
 * The organizations besides Acme. The rest of the mock knows a single
 * organization, so these hold only projects without secrets: enough to switch
 * between organizations and to start a new one.
 */

const ORGS = '/api/v1/orgs';
const SESSION_KEY = 'envark.mock.session';

interface SideOrg extends OrgRef {
  members: string[];
  /** Who administers it; the other members work on its projects. */
  admin: string;
  projects: ProjectSummary[];
}

const DAY = 86_400_000;

function project(
  name: string,
  title: string,
  description: string,
  environments: ProjectSummary['environments'],
  change?: { days: number; by: string },
): ProjectSummary {
  return {
    id: newId(),
    name,
    display_name: title,
    description,
    environments,
    key_count: environments.reduce((n, e) => n + e.key_count, 0),
    last_change: change && { at: new Date(Date.now() - change.days * DAY).toISOString(), by: change.by },
    referrer_count: 0,
    certificates: false,
    upload_certificate: false,
    create_kms_key: false,
    databases: false,
    add_database: false,
    kms: false,
  };
}

const seed = (): SideOrg[] => [
  {
    slug: 'h4rb0rx2',
    name: 'Harbor Labs',
    admin: 'erin',
    members: ['alice'],
    projects: [
      project(
        'field-notes',
        '田野笔记',
        '采集端与同步服务',
        [
          { name: 'dev', color: 'celadon', protected: false, key_count: 0 },
          { name: 'prod', color: 'indigo', protected: true, key_count: 0 },
        ],
        { days: 1, by: 'erin' },
      ),
      project('tide-map', '潮汐图', '', [{ name: 'dev', color: 'celadon', protected: false, key_count: 0 }], {
        days: 12,
        by: 'alice',
      }),
    ],
  },
];

let orgs = seed();

/** Accounts of the instance that are not in Acme, for inviting them there. */
export const OUTSIDERS = ['erin', 'heidi'];

/** Of an existing user, or mailed to an address with the token of its link. */
type SideInvitation = MyInvitation & { username?: string; email?: string; token?: string };

/** Invitations to the organizations besides Acme. */
const seedInvitations = (): SideInvitation[] => [
  {
    id: newId(),
    username: 'alice',
    org_name: 'North Pier',
    invited_by: 'erin',
    roles: [{ id: 'auditor', name: 'auditor', builtin: true }],
    groups: [],
    expires_at: new Date(Date.now() + 6.5 * DAY).toISOString(),
  },
  {
    id: newId(),
    email: 'alice@acme.example',
    token: 'south-pier',
    org_name: 'South Pier',
    invited_by: 'heidi',
    roles: [],
    groups: [],
    expires_at: new Date(Date.now() + 6.5 * DAY).toISOString(),
  },
];

let invitations = seedInvitations();

/** Who registered on their own: the only users of the mock outside Acme. */
export const newcomers = new Set<string>();

export function resetOrgs() {
  orgs = seed();
  invitations = seedInvitations();
  newcomers.clear();
}

const byToken = (token: string) => invitations.find((i) => i.token === token);

/** The invitation of a mailed link, as its holder sees it. */
export function linkInvitation(token: string): LinkInvitationOutputBody | undefined {
  const i = byToken(token);
  if (!i?.email) return undefined;
  const { org_name, email, roles, groups, invited_by, expires_at } = i;
  const has_account = db.users.some((u) => u.email === email);
  return { org_name, email, has_account, roles, groups, invited_by, expires_at };
}

/** Uses up the invitation of a link; false when there is none. */
export function spendLink(token: string): boolean {
  const i = byToken(token);
  invitations = invitations.filter((x) => x !== i);
  return i !== undefined;
}

/** Takes a user into the organization a link invites to. */
export function joinSideOrg(token: string, username: string): OrgRef | undefined {
  const i = byToken(token);
  if (!i || !spendLink(token)) return undefined;
  return enter(i, username);
}

function enter(i: SideInvitation, username: string): OrgRef {
  const org = { slug: Math.random().toString(36).slice(2, 10).padEnd(8, '0'), name: i.org_name };
  orgs.push({ ...org, admin: i.invited_by, members: [username], projects: [] });
  return org;
}

/** For tests: puts a user of Acme into Harbor Labs as well. */
export function share(username: string) {
  orgs[0]?.members.push(username);
}

/** Whether a user of Acme is in another organization too. */
export const isShared = (username: string) => orgs.some((o) => o.members.includes(username));

/** The organizations of a user, Acme first: every mock user is in it but those who registered on their own. */
export function orgsOf(u: MUser): OrgRef[] {
  return [
    ...(newcomers.has(u.username) ? [] : [{ slug: db.org.slug, name: db.org.name }]),
    ...orgs.filter((o) => o.members.includes(u.username)).map(({ slug, name }) => ({ slug, name })),
  ];
}

function problem(status: number, code: string, location?: string) {
  const body: Problem = { status, code, title: code, errors: location ? [{ location, code }] : [] };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const caller = () => db.users.find((u) => u.username === globalThis.localStorage?.getItem(SESSION_KEY));

async function answer({ request, params }: { request: Request; params: PathParams }) {
  const o = orgs.find((x) => x.slug === params.org);
  // Not one of these: the handlers of Acme answer.
  if (!o) return undefined;
  const u = caller();
  if (!u) return problem(401, 'unauthenticated');
  if (!o.members.includes(u.username)) return problem(403, 'forbidden');
  const admin = o.admin === u.username;
  const [section, name, , env] = new URL(request.url).pathname.slice(`${ORGS}/${o.slug}/`.length).split('/');

  if (!section)
    return HttpResponse.json<OrgAccessOutputBody>({
      slug: o.slug,
      name: o.name,
      permissions: admin ? { 'secrets.projects': 'edit' } : {},
    });
  if (section === 'approval-requests-summary')
    return HttpResponse.json<ApprovalSummaryOutputBody>({
      pending: 0,
      review: false,
      decide: false,
      protection: false,
      protect: false,
    });
  if (section === 'approval-requests') return HttpResponse.json({ requests: [] });
  if (section === 'certs') return HttpResponse.json({ certificates: [] });
  if (section === 'ca-certificates') return HttpResponse.json({ certificates: [] });
  if (section === 'kms') return HttpResponse.json({ keys: [] });
  if (section !== 'projects') return problem(404, 'not_found');

  if (!name) {
    if (request.method === 'GET')
      return HttpResponse.json<ProjectListBody>({ can_create: admin, projects: o.projects });
    if (!admin) return problem(403, 'forbidden');
    const body = (await request.json()) as CreateProjectInputBody;
    if (o.projects.some((p) => p.name === body.name)) return problem(409, 'name_taken', 'body.name');
    o.projects.push(
      project(
        body.name,
        body.display_name ?? '',
        body.description ?? '',
        (body.environments ?? []).map((e) => ({ ...e, protected: false, key_count: 0 })),
      ),
    );
  }
  const p = o.projects.at(name ? o.projects.findIndex((x) => x.name === name) : -1);
  if (!p || (name && p.name !== name)) return problem(404, 'not_found');
  if (request.method !== 'GET' && name) return problem(403, 'forbidden');
  if (!env) {
    const body: Project = {
      id: p.id,
      name: p.name,
      display_name: p.display_name,
      description: p.description,
      created_at: new Date().toISOString(),
      environments: p.environments,
      can: { update: false, delete: false, manage_environments: false },
      version: '1',
    };
    return HttpResponse.json(body, { status: name ? 200 : 201 });
  }
  const environment = p.environments.find((e) => e.name === env);
  if (!environment) return problem(404, 'not_found');
  return HttpResponse.json<EnvironmentViewBody>({
    environment,
    folders: [{ path: '/', key_count: 0, can: { write: false, delete: false } }],
    secrets: [],
    can: { rollback: false, delete: false },
    file_size_limit: 1024 * 1024,
  });
}

export const orgHandlers = [
  // Like createOrg in internal/identity/orgs.go.
  http.post(ORGS, async ({ request }) => {
    const u = caller();
    if (!u) return problem(401, 'unauthenticated');
    if (!u.instanceAdmin) return problem(403, 'forbidden');
    const name = ((await request.json()) as CreateOrgInputBody).name.trim();
    if (!name) return problem(422, 'validation_failed', 'body.name');
    const slug = Math.random().toString(36).slice(2, 10).padEnd(8, '0');
    orgs.push({ slug, name, admin: u.username, members: [u.username], projects: [] });
    return HttpResponse.json<OrgRef>({ slug, name }, { status: 201 });
  }),
  // Like the answers in internal/members/invitations.go.
  http.get('/api/v1/me/invitations', () => {
    const u = caller();
    if (!u) return problem(401, 'unauthenticated');
    const mine = invitations.filter((i) => i.username === u.username);
    return HttpResponse.json<MyInvitationsOutputBody>({
      invitations: mine.map(({ username: _u, email: _e, token: _t, ...i }) => i),
    });
  }),
  ...(['accept', 'decline'] as const).map((verb) =>
    http.post(`/api/v1/me/invitations/:id/${verb}`, ({ params }) => {
      const u = caller();
      if (!u) return problem(401, 'unauthenticated');
      const i = invitations.find((x) => x.id === params.id && x.username === u.username);
      if (!i) return problem(404, 'not_found');
      invitations = invitations.filter((x) => x !== i);
      if (verb === 'decline') return new HttpResponse(null, { status: 204 });
      return HttpResponse.json<OrgRef>(enter(i, u.username));
    }),
  ),
  http.all(`${ORGS}/:org`, answer),
  http.all(`${ORGS}/:org/*`, answer),
];
