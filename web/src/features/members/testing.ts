import type { QueryClient } from '@tanstack/react-query';
import { waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach } from 'vitest';
import type { MetaOutputBody } from '@/api/gen/types.gen';
import { renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { memberHandlers, resetMembers } from '@/mocks/members';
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
