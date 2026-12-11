import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { db } from '@/mocks/handlers';
import { addPasskey, setLoginIdp, ssoState } from '@/mocks/sso';
import { routeTree } from '@/routeTree.gen';
import { stubPasskeys } from '@/test/passkeys';
import { ToastProvider } from '@/ui';
import { browser } from './auth';

function renderAt(path: string) {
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

const pathname = (router: ReturnType<typeof renderAt>['router']) => router.state.location.pathname;

function userNamed(name: string) {
  const u = db.users.find((x) => x.username === name);
  if (!u) throw new Error(`no user ${name}`);
  return u;
}

const authentik = () => {
  const p = ssoState().idps.find((x) => x.name === 'Authentik');
  if (!p) throw new Error('no Authentik');
  return p;
};

/** Clicks 使用 <name> 登录 and returns where the browser was sent. */
async function startAt(name: string, redirect?: string) {
  const assign = vi.spyOn(browser, 'assign').mockImplementation(() => {});
  const { user } = renderAt(redirect ? `/login?redirect=${encodeURIComponent(redirect)}` : '/login');
  await user.click(await screen.findByRole('button', { name: `使用 ${name} 登录` }));
  await waitFor(() => expect(assign).toHaveBeenCalledTimes(1));
  const url = assign.mock.calls[0]?.[0] ?? '';
  cleanup();
  return url;
}

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('single sign-on', () => {
  it('shows a button per identity provider under the password form', async () => {
    renderAt('/login');
    expect(await screen.findByRole('button', { name: '使用 Authentik 登录' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '使用 Keycloak 登录' })).toBeTruthy();
    expect(screen.getByText('或')).toBeTruthy();
  });

  it('logs in through the provider and returns to the requested page', async () => {
    setLoginIdp(userNamed('bob').id, authentik().id);
    const target = `/o/${db.org.slug}/profile`;
    const url = await startAt('Authentik', target);
    expect(url).toMatch(/^\/auth\/oidc\/callback\?state=.+&code=.+/);

    // The provider sends the browser back to the console.
    const { router } = renderAt(url);
    await waitFor(() => expect(pathname(router)).toBe(target));
    expect(db.audit[0]).toMatchObject({ action: 'auth.login', actor: 'bob' });
  });

  it('asks for the second factor after the provider when one is bound', async () => {
    setLoginIdp(userNamed('carol').id, authentik().id);
    const url = await startAt('Authentik');
    const { router } = renderAt(url);
    await waitFor(() => expect(pathname(router)).toBe('/login/verify'));
    expect(await screen.findByRole('heading', { name: '两步验证' })).toBeTruthy();
    expect(screen.getByText('carol')).toBeTruthy();
  });

  it('refuses an identity no user was added for, and a callback used twice', async () => {
    const url = await startAt('Keycloak');
    renderAt(url);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '没有与此身份对应的 EnvArk 用户');
    expect(db.audit[0]).toMatchObject({ action: 'auth.login_failed', resource: 'Keycloak' });
    cleanup();

    renderAt(url);
    expect(await screen.findByRole('alert')).toHaveProperty(
      'textContent',
      '登录请求已过期，或不是在此浏览器发起的',
    );
    expect(screen.getByRole('button', { name: '返回登录' })).toBeTruthy();
  });

  it('says when the provider refused the login', async () => {
    const { router, user } = renderAt('/auth/oidc/callback?error=access_denied&state=x');
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '身份提供方拒绝了登录');
    await user.click(screen.getByRole('button', { name: '返回登录' }));
    await waitFor(() => expect(pathname(router)).toBe('/login'));
  });
});

describe('two-step verification with a Passkey', () => {
  async function passwordStep(username: string) {
    const target = `/o/${db.org.slug}/profile`;
    const view = renderAt(`/login?redirect=${encodeURIComponent(target)}`);
    await view.user.type(await screen.findByLabelText('账号'), username);
    await view.user.type(screen.getByLabelText('密码'), 'envark-demo');
    await view.user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(view.router)).toBe('/login/verify'));
    return { ...view, target };
  }

  it('offers the methods the user has and logs in with a Passkey', async () => {
    const key = stubPasskeys();
    addPasskey(userNamed('carol').id, key.register(), 'MacBook Pro');
    const { router, user, target } = await passwordStep('carol');

    const totp = await screen.findByRole('button', { name: 'TOTP 验证码' });
    expect(totp.getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Passkey' }));
    expect(screen.queryByRole('group', { name: '6 位验证码' })).toBeNull();

    await user.click(screen.getByRole('button', { name: '使用 Passkey 验证' }));
    await waitFor(() => expect(pathname(router)).toBe(target));
    expect(key.get).toHaveBeenCalledTimes(1);
  });

  it('starts with the Passkey when it is the only second factor', async () => {
    const key = stubPasskeys();
    addPasskey(userNamed('bob').id, key.register(), 'YubiKey');
    await passwordStep('bob');
    expect(await screen.findByRole('button', { name: '使用 Passkey 验证' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'TOTP 验证码' })).toBeNull();
  });

  it('says so when the Passkey prompt is dismissed, and can try again', async () => {
    const key = stubPasskeys();
    addPasskey(userNamed('bob').id, key.register(), 'YubiKey');
    const { router, user, target } = await passwordStep('bob');

    key.cancelNext();
    await user.click(await screen.findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'Passkey 验证已取消或超时');
    expect(pathname(router)).toBe('/login/verify');

    await user.click(screen.getByRole('button', { name: '使用 Passkey 验证' }));
    await waitFor(() => expect(pathname(router)).toBe(target));
  });

  it('says why the server refused the Passkey', async () => {
    const key = stubPasskeys();
    const bob = userNamed('bob');
    addPasskey(bob.id, key.register(), 'YubiKey');
    // The key is unbound on another device while the prompt is open.
    const answer = key.get.getMockImplementation();
    key.get.mockImplementationOnce(async (options) => {
      ssoState().passkeys[bob.id] = [];
      if (!answer) throw new Error('no authenticator');
      return answer(options);
    });
    const { router, user } = await passwordStep('bob');
    await user.click(await screen.findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'Passkey 未通过验证');
    expect(pathname(router)).toBe('/login/verify');
  });
});
