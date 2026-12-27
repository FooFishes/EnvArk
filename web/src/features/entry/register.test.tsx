import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { setUpMail } from '@/mocks/certsDb';
import { db, resetDB } from '@/mocks/handlers';
import { st } from '@/mocks/membersDb';
import { routeTree } from '@/routeTree.gen';
import { ToastProvider } from '@/ui';

const SESSION = 'envark.mock.session';
const slow = { timeout: 3000 };

function renderAt(path: string, username?: string) {
  if (username) localStorage.setItem(SESSION, username);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { router, user: userEvent.setup() };
}

beforeEach(() => {
  cleanup();
  localStorage.removeItem(SESSION);
  resetDB();
});

describe('invitation link', () => {
  it('creates an account for the invited address and joins', async () => {
    const { router, user } = renderAt('/invite/demo-invite');
    expect(await screen.findByRole('heading', { name: /^加入 / }, slow)).toBeTruthy();
    expect((screen.getByLabelText('邮箱') as HTMLInputElement).value).toBe('iris@partner.example');
    // The username is suggested from the address.
    expect((screen.getByLabelText('账号') as HTMLInputElement).value).toBe('iris');
    const submit = screen.getByRole('button', { name: '创建账号并加入' });
    await user.type(screen.getByLabelText('密码'), 'short');
    await user.click(submit);
    expect(db.users.some((u) => u.username === 'iris')).toBe(false);
    await user.type(screen.getByLabelText('密码'), '-but-longer');
    await user.click(submit);

    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect(await screen.findByText(/^已加入 /)).toBeTruthy();
    expect(db.users.find((u) => u.username === 'iris')?.email).toBe('iris@partner.example');
    expect(st().invitations.some((i) => i.token === 'demo-invite')).toBe(false);
  });

  it('joins with the account that is logged in, whatever its email', async () => {
    const { router, user } = renderAt('/invite/south-pier', 'alice');
    await user.click(await screen.findByRole('button', { name: '以 alice 的账号加入' }, slow));
    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect((await screen.findAllByText('South Pier')).length).toBeGreaterThan(0);
  });

  it('sends someone with an account to the login and back', async () => {
    const { router, user } = renderAt('/invite/south-pier');
    await user.click(await screen.findByRole('button', { name: '登录后加入' }, slow));
    await user.type(await screen.findByLabelText('账号', undefined, slow), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/invite/south-pier'), slow);
    expect(await screen.findByRole('button', { name: '以 alice 的账号加入' })).toBeTruthy();
  });

  it('declines without an account, which uses the link up', async () => {
    const first = renderAt('/invite/demo-invite');
    await first.user.click(await screen.findByRole('button', { name: '拒绝邀请' }, slow));
    expect(await screen.findByRole('heading', { name: '已拒绝邀请' })).toBeTruthy();
    cleanup();
    renderAt('/invite/demo-invite');
    expect(await screen.findByRole('heading', { name: '邀请已失效' }, slow)).toBeTruthy();
  });
});

describe('registration', () => {
  it('is closed at first: no way in from the login page', async () => {
    renderAt('/login');
    await screen.findByLabelText('账号', undefined, slow);
    expect(screen.queryByRole('button', { name: '注册账号' })).toBeNull();
    cleanup();
    renderAt('/register');
    expect(await screen.findByRole('heading', { name: '未开放注册' }, slow)).toBeTruthy();
  });

  it('goes from the login page over a mailed link to an account without organizations', async () => {
    setUpMail();
    db.registration = true;
    const first = renderAt('/login');
    await first.user.click(await screen.findByRole('button', { name: '注册账号' }, slow));
    await first.user.type(await screen.findByLabelText('邮箱', undefined, slow), 'judy@home.example');
    await first.user.click(screen.getByRole('button', { name: '发送注册链接' }));
    expect(await screen.findByRole('heading', { name: '查看邮箱' })).toBeTruthy();
    cleanup();

    const { router, user } = renderAt('/register/judy@home.example');
    await user.type(await screen.findByLabelText('密码', undefined, slow), 'long-enough-1');
    await user.click(screen.getByRole('button', { name: '创建账号' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/'), slow);
    expect(db.users.find((u) => u.username === 'judy')?.email).toBe('judy@home.example');
    expect(screen.queryByText(db.org.name)).toBeNull();
  });

  it('says that a used registration link no longer works', async () => {
    setUpMail();
    db.registration = true;
    renderAt('/register/unknown');
    expect(await screen.findByRole('heading', { name: '链接已失效' }, slow)).toBeTruthy();
  });

  it('is opened in the instance settings', async () => {
    setUpMail();
    const { user } = renderAt(`/o/${ORG}/instance/registration`, 'alice');
    const box = await screen.findByRole('switch', { name: '开放注册' }, slow);
    expect(box.getAttribute('aria-checked')).toBe('false');
    await user.click(box);
    expect(await screen.findByText('已开放注册')).toBeTruthy();
    expect(db.registration).toBe(true);
  });

  it('cannot be opened without a mail server', async () => {
    renderAt(`/o/${ORG}/instance/registration`, 'alice');
    const box = await screen.findByRole('switch', { name: '开放注册' }, slow);
    expect(box.getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('link', { name: '配置邮件发信' })).toBeTruthy();
  });
});
