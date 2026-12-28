import { HttpResponse, http } from 'msw';
import type {
  CompleteRegistrationInputBody,
  LinkInvitationOutputBody,
  OrgRef,
  Problem,
  RegisterByInvitationInputBody,
  RegistrationSettingsOutputBody,
  UpdateRegistrationSettingsInputBody,
} from '@/api/gen/types.gen';
import { isEmail } from '@/lib/email';
import { certsState } from './certsDb';
import { type MUser, newId } from './db';
import { audit, db, markVerified } from './handlers';
import { invitationView } from './members';
import { memberId, st, syncRoles, userByName } from './membersDb';
import { joinSideOrg, linkInvitation, newcomers, spendLink } from './orgs';
import { staleAnswer, versionOf } from './version';

/*
 * Accounts people make for themselves, like internal/identity/registration.go
 * and internal/members/invitelinks.go. The mock mails nothing: the token of a
 * registration link is the address itself.
 */

const API = '/api/v1';
const SESSION_KEY = 'envark.mock.session';

/** The addresses whose registration link was not used yet. */
let registering = new Set<string>();

export function resetRegistration() {
  registering = new Set();
}

/** Whether anyone may register now: it needs a mail server as well. */
export const registrationOpen = () => db.registration && certsState().mail !== null;

function problem(status: number, code: string, location?: string) {
  const body: Problem = { status, code, title: code, errors: location ? [{ location, code }] : [] };
  return HttpResponse.json(body, { status, headers: { 'Content-Type': 'application/problem+json' } });
}

const caller = () => db.users.find((u) => u.username === globalThis.localStorage?.getItem(SESSION_KEY));

function settings(): RegistrationSettingsOutputBody {
  return {
    open: db.registration,
    missing: certsState().mail ? undefined : 'mail_not_configured',
    version: versionOf(db.registration),
  };
}

/** Creates the account and logs it in, or answers why not. */
function createAccount(username: string, password: string, email: string): MUser | Response {
  if (!/^[A-Za-z0-9._-]{1,64}$/.test(username)) return problem(422, 'validation_failed', 'body.username');
  if ([...password].length < 10) return problem(422, 'validation_failed', 'body.password');
  if (userByName(username)) return problem(409, 'name_taken', 'body.username');
  const u: MUser = {
    id: newId(),
    username,
    displayName: '',
    email,
    emailVerified: true,
    password,
    totp: false,
    instanceAdmin: false,
    role: 'member',
  };
  db.users.push(u);
  localStorage.setItem(SESSION_KEY, username);
  markVerified();
  return u;
}

/** Takes the user into the organization that invited them. */
function join(token: string, u: MUser): OrgRef | undefined {
  const at = st().invitations.findIndex((i) => i.token === token);
  const i = st().invitations[at];
  if (!i) return joinSideOrg(token, u.username);
  st().invitations.splice(at, 1);
  newcomers.delete(u.username);
  for (const id of i.roles)
    st().bindings.push({
      id: memberId(),
      ...(id === 'org_admin' || id === 'auditor'
        ? { builtin: id, roleId: null }
        : { builtin: null, roleId: id }),
      subjectType: 'user',
      subjectId: u.id,
    });
  for (const g of st().groups.filter((x) => i.groups.includes(x.id)))
    g.members.push({ userId: u.id, addedAt: new Date().toISOString() });
  syncRoles();
  audit(u.username, 'member.join', 'user', u.username, { invited_email: i.email });
  return { slug: db.org.slug, name: db.org.name };
}

const invitedBy = (token: string) => st().invitations.find((i) => i.token === token);

export const registrationHandlers = [
  http.get(`${API}/instance/registration`, () => {
    if (!caller()?.instanceAdmin) return problem(403, 'forbidden');
    return HttpResponse.json(settings());
  }),
  http.put(`${API}/instance/registration`, async ({ request }) => {
    const u = caller();
    if (!u?.instanceAdmin) return problem(403, 'forbidden');
    const body = (await request.json()) as UpdateRegistrationSettingsInputBody;
    const now = settings();
    const refused = staleAnswer(body.version, now.version);
    if (refused) return refused;
    if (body.open && now.missing) return problem(409, now.missing);
    db.registration = body.open;
    audit(u.username, 'instance.registration_update', 'instance', 'registration', { open: body.open });
    return HttpResponse.json(settings());
  }),

  http.post(`${API}/auth/register`, async ({ request }) => {
    if (!registrationOpen()) return problem(403, 'registration_closed');
    const email = ((await request.json()) as { email: string }).email.trim();
    if (!isEmail(email)) return problem(422, 'validation_failed', 'body.email');
    if (registering.has(email)) return problem(429, 'rate_limited');
    registering.add(email);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post(`${API}/auth/register/check`, async ({ request }) => {
    if (!registrationOpen()) return problem(403, 'registration_closed');
    const { token } = (await request.json()) as { token: string };
    if (!registering.has(token)) return problem(404, 'not_found');
    return HttpResponse.json({ email: token });
  }),
  http.post(`${API}/auth/register/complete`, async ({ request }) => {
    if (!registrationOpen()) return problem(403, 'registration_closed');
    const b = (await request.json()) as CompleteRegistrationInputBody;
    if (!registering.has(b.token)) return problem(404, 'not_found');
    const u = createAccount(b.username.trim(), b.password, b.token);
    if (u instanceof Response) return u;
    registering.delete(b.token);
    newcomers.add(u.username);
    audit(u.username, 'user.register', 'user', u.username, { email: b.token });
    return new HttpResponse(null, { status: 204 });
  }),

  http.post(`${API}/invitations/open`, async ({ request }) => {
    const { token } = (await request.json()) as { token: string };
    const i = invitedBy(token);
    const side = linkInvitation(token);
    if (i) {
      const { roles, groups, invited_by, expires_at } = invitationView(i);
      const email = i.email ?? '';
      return HttpResponse.json<LinkInvitationOutputBody>({
        org_name: db.org.name,
        email,
        has_account: db.users.some((u) => u.email === email),
        roles,
        groups,
        invited_by,
        expires_at,
      });
    }
    return side ? HttpResponse.json<LinkInvitationOutputBody>(side) : problem(404, 'not_found');
  }),
  http.post(`${API}/invitations/join`, async ({ request }) => {
    const u = caller();
    if (!u) return problem(401, 'unauthenticated');
    const { token } = (await request.json()) as { token: string };
    if (invitedBy(token) && !newcomers.has(u.username)) return problem(409, 'already_member');
    const org = join(token, u);
    return org ? HttpResponse.json(org) : problem(404, 'not_found');
  }),
  http.post(`${API}/invitations/register`, async ({ request }) => {
    const b = (await request.json()) as RegisterByInvitationInputBody;
    const email = invitedBy(b.token)?.email ?? linkInvitation(b.token)?.email;
    if (!email) return problem(404, 'not_found');
    const u = createAccount(b.username.trim(), b.password, email);
    if (u instanceof Response) return u;
    newcomers.add(u.username);
    return HttpResponse.json(join(b.token, u));
  }),
  http.post(`${API}/invitations/decline`, async ({ request }) => {
    const { token } = (await request.json()) as { token: string };
    const at = st().invitations.findIndex((i) => i.token === token);
    if (at >= 0) st().invitations.splice(at, 1);
    else if (!spendLink(token)) return problem(404, 'not_found');
    return new HttpResponse(null, { status: 204 });
  }),
];
