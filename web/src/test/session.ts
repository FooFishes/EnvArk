import { HttpResponse, http } from 'msw';
import type {
  MeOutputBody,
  OrgAccessOutputBody,
  OrgRef,
  PasskeyOptionsOutputBody,
  ProjectListBody,
  ProjectSummary,
  User,
} from '@/api/gen/types.gen';
import { problem } from './requests';
import { server } from './setup';

/** Stands in for the session cookie, which the tests cannot see. */
const SESSION = 'envark.mock.session';

/** What the server does to the browser's session along with an answer. */
export const session = {
  start: (username: string) => localStorage.setItem(SESSION, username),
  end: () => localStorage.removeItem(SESSION),
  user: () => localStorage.getItem(SESSION),
};

/** The own account as the server answers it: one with a password, no identity provider and no second factor. */
export function account(username: string, over: Partial<User> = {}): User {
  return {
    id: `${username}-id`,
    username,
    display_name: username,
    email: `${username}@acme.example`,
    email_verified: true,
    is_instance_admin: false,
    has_password: true,
    current_password_required: over.has_password ?? true,
    reauth_required: false,
    identities: [],
    totp_enabled: false,
    passkey_enabled: false,
    language: 'zh-CN',
    ...over,
  };
}

/** Answers who is logged in: the user while their session lasts, else 401. */
export function serveMe(user: User, orgs: OrgRef[] = []) {
  server.use(
    http.get('/api/v1/me', () =>
      session.user() === user.username
        ? HttpResponse.json<MeOutputBody>({ user, orgs })
        : problem(401, 'unauthenticated'),
    ),
  );
}

/** Answers what the user may do in every organization, and the projects they see there. */
export function serveOrg(permissions: OrgAccessOutputBody['permissions'], projects: ProjectSummary[] = []) {
  server.use(
    http.get('/api/v1/orgs/:org', ({ params }) =>
      HttpResponse.json<OrgAccessOutputBody>({ slug: String(params.org), name: 'Acme', permissions }),
    ),
    http.get('/api/v1/orgs/:org/projects', () =>
      HttpResponse.json<ProjectListBody>({ can_create: false, projects }),
    ),
  );
}

/** The options of a Passkey prompt that accepts these credentials. */
export function passkeyPrompt(...ids: string[]) {
  return HttpResponse.json<PasskeyOptionsOutputBody>({
    options: {
      challenge: 'Y2hhbGxlbmdl',
      timeout: 300_000,
      rpId: 'localhost',
      allowCredentials: ids.map((id) => ({ type: 'public-key', id })),
      userVerification: 'preferred',
    },
  });
}
