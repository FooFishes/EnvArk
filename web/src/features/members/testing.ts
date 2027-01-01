import type { QueryClient } from '@tanstack/react-query';
import { waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach } from 'vitest';
import type {
  CreatePolicyInputBody,
  Grant,
  MemberDetailOutputBody,
  MemberSummary,
  MetaOutputBody,
  PoliciesOutputBody,
  Policy,
  Provider,
  ProvidersOutputBody,
  Subject,
} from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { memberHandlers, resetMembers } from '@/mocks/members';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

let client: QueryClient | null = null;

/** Renders the console like renderApp, and lets the test end only once its requests are done. */
export function renderMembers(...args: Parameters<typeof renderApp>) {
  const view = renderApp(...args);
  client = view.queryClient;
  return view;
}

/** Serves 成员与权限 from the members mock, with the `members` capability delivered. */
export function serveMembers() {
  beforeEach(() => {
    resetMembers();
    server.use(
      ...memberHandlers,
      http.get('/api/v1/meta', () =>
        HttpResponse.json<MetaOutputBody>({
          version: 'dev (mock)',
          api_version: 1,
          initialized: db.initialized,
          sealed: false,
          capabilities: ['secrets', 'secret_references', 'audit', 'org_settings', 'members', 'orgs'],
          registration: false,
          mcp: false,
        }),
      ),
    );
  });
  // A request cut off by the handler reset would reach the network.
  afterEach(async () => {
    const qc = client;
    client = null;
    if (!qc) return;
    await waitFor(() => {
      if (qc.isFetching() || qc.isMutating()) throw new Error('requests in flight');
    });
  });
}

export const AUTHENTIK: Provider = { id: 'authentik-id', name: 'Authentik' };
export const KEYCLOAK: Provider = { id: 'keycloak-id', name: 'Keycloak' };

/** Answers the login methods with Authentik and Keycloak. */
export function serveLoginProviders() {
  server.use(
    http.get('/api/v1/auth/providers', () =>
      HttpResponse.json<ProvidersOutputBody>({
        password: true,
        passkey: true,
        passkey_login: true,
        email_link: false,
        providers: [AUTHENTIK, KEYCLOAK],
      }),
    ),
  );
}

/** 组织管理员, granted to the user or through a user group. */
export function orgAdmin(via?: Grant['via']): Grant {
  return {
    binding_id: 'org-admin-binding',
    role: { id: 'org_admin', name: 'org_admin', builtin: true },
    via,
  };
}

/** A user as the server answers them: with a password, an email and no role but member. */
export function member(username: string, over: Partial<MemberSummary> = {}): MemberSummary {
  return {
    id: `${username}-id`,
    username,
    display_name: username,
    email: `${username}@acme.example`,
    roles: [{ role: { id: 'member', name: 'member', builtin: true } }],
    groups: [],
    mfa: [],
    has_password: true,
    identities: [],
    disabled: false,
    shared: false,
    joined_at: '2026-01-01T00:00:00Z',
    version: 'v1',
    ...over,
  };
}

/** Answers a user's detail with what `current` returns at the time of each request. */
export function serveMember(username: string, current: () => MemberSummary) {
  server.use(
    http.get(`/api/v1/orgs/${ORG}/members/${username}`, () =>
      HttpResponse.json<MemberDetailOutputBody>({
        member: current(),
        groups: [],
        policies: [],
        permissions: {},
        is_self: localStorage.getItem('envark.mock.session') === username,
      }),
    ),
  );
}

/** Serves the path policies: none at first, then those created for the subject. Returns the requests that create one. */
export function servePolicies(subject: Subject) {
  const POLICIES = '/api/v1/orgs/:org/policies';
  const policies: Policy[] = [];
  server.use(
    http.get(POLICIES, () => HttpResponse.json<PoliciesOutputBody>({ policies })),
    http.post<never, CreatePolicyInputBody>(POLICIES, async ({ request }) => {
      const body = await request.json();
      const created: Policy = {
        id: `policy-${policies.length + 1}`,
        subject,
        project: { id: `${body.project}-id`, name: body.project },
        scope: body.scope,
        actions: body.actions,
        single_use: false,
        created_at: '2026-12-01T00:00:00Z',
        created_by: 'alice',
      };
      policies.push(created);
      return HttpResponse.json<Policy>(created, { status: 201 });
    }),
  );
  return recordRequests('post', POLICIES);
}
