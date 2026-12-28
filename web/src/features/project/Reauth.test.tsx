import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { deleteEnvironment } from '@/api/gen/sdk.gen';
import type { User } from '@/api/gen/types.gen';
import { stubPasskeys } from '@/test/passkeys';
import { problem, recordRequests } from '@/test/requests';
import { account, passkeyPrompt, serveMe, session } from '@/test/session';
import { server } from '@/test/setup';
import { useReauth } from './Reauth';

const target = { org: 'acme', project: 'web', env: 'dev' };
const ENV_ENDPOINT = '/api/v1/orgs/:org/projects/:project/environments/:env';

/** One guarded deletion: an environment. */
function Harness() {
  const { guard, dialog } = useReauth();
  return (
    <>
      <button
        type="button"
        onClick={() =>
          void guard('删除环境 dev', async () => {
            await deleteEnvironment({ path: target, throwOnError: true });
          })
        }
      >
        删除
      </button>
      {dialog}
    </>
  );
}

function renderHarness(user: User) {
  session.start(user.username);
  serveMe(user);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createRouter({
    routeTree: createRootRoute({ component: Harness }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return userEvent.setup();
}

/** The deletion needs a recent verification; once the server has one, it goes through. */
function serveDeletion() {
  server.use(
    http.delete(ENV_ENDPOINT, () => problem(403, 'reauth_required'), { once: true }),
    http.delete(ENV_ENDPOINT, () => new HttpResponse(null, { status: 204 })),
  );
  return recordRequests('delete', ENV_ENDPOINT);
}

const DELETION = {
  method: 'DELETE',
  path: '/api/v1/orgs/acme/projects/web/environments/dev',
  body: undefined,
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('重新验证身份 with a Passkey', () => {
  it('confirms with a Passkey and runs the deletion again', async () => {
    const key = stubPasskeys();
    const id = key.register();
    const deletions = serveDeletion();
    server.use(
      http.post('/api/v1/auth/reauth/passkey/start', () => passkeyPrompt(id)),
      http.post('/api/v1/auth/reauth', () => new HttpResponse(null, { status: 204 })),
    );
    const verifications = recordRequests('post', '/api/v1/auth/reauth');
    const user = renderHarness(account('alice', { passkey_enabled: true }));

    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(dialog).getByText('距上次验证已超过 10 分钟，删除环境 dev 前需重新验证。')).toBeTruthy();
    expect(deletions).toEqual([DELETION]);
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    expect(key.get).toHaveBeenCalledTimes(1);
    expect(verifications.map((r) => r.body)).toEqual([{ passkey: expect.objectContaining({ id }) }]);
    expect(deletions).toEqual([DELETION, DELETION]);
  });

  it('says why a Passkey was not accepted and keeps the dialog open', async () => {
    const key = stubPasskeys();
    const id = key.register();
    const deletions = serveDeletion();
    server.use(http.post('/api/v1/auth/reauth/passkey/start', () => passkeyPrompt(id)));
    const user = renderHarness(account('alice', { passkey_enabled: true }));

    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    key.cancelNext();
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      'Passkey 验证已取消或超时',
    );
    expect(within(dialog).getByLabelText('密码')).toBeTruthy();
    expect(deletions).toEqual([DELETION]);
  });

  it('offers no Passkey to a user without one', async () => {
    stubPasskeys();
    serveDeletion();
    const user = renderHarness(account('alice'));
    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    // The dialog knows the user by now, and so their ways to confirm.
    expect(await within(dialog).findByText('alice')).toBeTruthy();
    expect(within(dialog).getByLabelText('密码')).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: '使用 Passkey 验证' })).toBeNull();
  });
});
