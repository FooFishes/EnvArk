import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { deleteEnvironment } from '@/api/gen/sdk.gen';
import { db } from '@/mocks/handlers';
import { addPasskey } from '@/mocks/sso';
import { stubPasskeys } from '@/test/passkeys';
import { useReauth } from './Reauth';

/** One guarded deletion: an environment of the first project. */
function target() {
  const env = db.envs[0];
  const project = db.projects.find((p) => p.id === env?.projectId);
  if (!env || !project) throw new Error('no environment');
  return { project: project.name, env: env.name };
}

function Harness() {
  const { guard, dialog } = useReauth();
  const { project, env } = target();
  return (
    <>
      <button
        type="button"
        onClick={() =>
          void guard(`删除环境 ${env}`, async () => {
            await deleteEnvironment({ path: { org: db.org.slug, project, env }, throwOnError: true });
          })
        }
      >
        删除
      </button>
      {dialog}
    </>
  );
}

function renderHarness(username: string) {
  localStorage.setItem('envark.mock.session', username);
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

const userNamed = (name: string) => {
  const u = db.users.find((x) => x.username === name);
  if (!u) throw new Error(`no user ${name}`);
  return u;
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('重新验证身份 with a Passkey', () => {
  it('confirms with a Passkey and runs the deletion again', async () => {
    const key = stubPasskeys();
    addPasskey(userNamed('alice').id, key.register(), 'MacBook Pro');
    const { project, env } = target();
    const user = renderHarness('alice');

    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(dialog).getByText(`距上次验证已超过 10 分钟，删除环境 ${env} 前需重新验证。`)).toBeTruthy();
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    expect(
      db.envs.some(
        (e) => e.name === env && db.projects.some((p) => p.name === project && p.id === e.projectId),
      ),
    ).toBe(false);
    expect(key.get).toHaveBeenCalledTimes(1);
  });

  it('says why a Passkey was not accepted and keeps the dialog open', async () => {
    const key = stubPasskeys();
    const alice = userNamed('alice');
    addPasskey(alice.id, key.register(), 'MacBook Pro');
    const user = renderHarness('alice');

    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    key.cancelNext();
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      'Passkey 验证已取消或超时',
    );
    expect(within(dialog).getByLabelText('密码')).toBeTruthy();
  });

  it('offers no Passkey to a user without one', async () => {
    stubPasskeys();
    const user = renderHarness('alice');
    await user.click(await screen.findByRole('button', { name: '删除' }));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(dialog).getByLabelText('密码')).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: '使用 Passkey 验证' })).toBeNull();
  });
});
