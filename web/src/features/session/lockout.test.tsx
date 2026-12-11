import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { db, setLoginFailures } from '@/mocks/handlers';
import { addPasskey } from '@/mocks/sso';
import { stubPasskeys } from '@/test/passkeys';
import { server } from '@/test/setup';

const LOCKED = '验证失败次数过多，已退出登录，15 分钟内不能登录';

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** carol starts removing her authenticator app; the server wants her identity confirmed first. */
async function openReauthOnProfile() {
  const view = renderApp(`/o/${ORG}/profile`, 'carol');
  await view.user.click(await screen.findByRole('button', { name: '解绑' }));
  const confirm = await screen.findByRole('alertdialog', { name: '解绑 TOTP？' });
  await view.user.click(within(confirm).getByRole('button', { name: '解绑' }));
  const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
  return { ...view, dialog };
}

describe('重新验证身份 failing too often', () => {
  it('ends the login and says why on the login page', async () => {
    const { user, router, dialog } = await openReauthOnProfile();
    // Nine failures so far, at login or reauth; the tenth locks the account.
    setLoginFailures('carol', 9);
    await user.type(within(dialog).getByLabelText('密码'), 'wrong-password');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: `/o/${ORG}/profile`, locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
    expect(localStorage.getItem('envark.mock.session')).toBeNull();
    expect(db.audit[0]).toMatchObject({
      action: 'auth.login_failed',
      resource: 'carol',
      detail: { reauth: true, locked: true },
    });

    // The account stays locked, even with the right password.
    await user.type(screen.getByLabelText('账号'), 'carol');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByText('尝试次数过多，稍后再试')).toBeTruthy();
    expect(screen.queryByText(LOCKED)).toBeNull();
  });

  it('refuses while the account is locked, and the login stays', async () => {
    const { user, router, dialog } = await openReauthOnProfile();
    setLoginFailures('carol', 10);
    await user.type(within(dialog).getByLabelText('密码'), 'envark-demo');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));
    expect(await within(dialog).findByText('尝试次数过多，稍后再试')).toBeTruthy();
    expect(router.state.location.pathname).toBe(`/o/${ORG}/profile`);
    expect(localStorage.getItem('envark.mock.session')).toBe('carol');
  });

  it('starts the count over once the identity is confirmed', async () => {
    const { user, dialog } = await openReauthOnProfile();
    setLoginFailures('carol', 9);
    await user.type(within(dialog).getByLabelText('密码'), 'envark-demo');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已解绑 TOTP')).toBeTruthy();
    // Nine more failures do not lock the account.
    const login = { username: 'carol', password: 'wrong' };
    for (let i = 0; i < 9; i++) {
      const res = await fetch('/api/v1/auth/login', { method: 'POST', body: JSON.stringify(login) });
      expect(res.status).toBe(401);
    }
  });

  it('ends the login from the dialog before a large deletion too', async () => {
    const { user, router } = renderApp(`/o/${ORG}/instance/idp`);
    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    setLoginFailures('alice', 9);
    await user.type(within(reauth).getByLabelText('密码'), 'wrong-password');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: `/o/${ORG}/instance/idp`, locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
  });

  it('ends the login when a Passkey answer reaches the limit', async () => {
    const key = stubPasskeys();
    const carol = db.users.find((u) => u.username === 'carol');
    if (!carol) throw new Error('no carol');
    addPasskey(carol.id, key.register(), 'MacBook Pro');
    // The Passkey is refused, and it was the tenth failure: the session ends.
    server.use(
      http.post('/api/v1/auth/reauth', () => {
        localStorage.removeItem('envark.mock.session');
        return HttpResponse.json(
          { status: 429, code: 'account_locked', title: 'account_locked' },
          { status: 429, headers: { 'Content-Type': 'application/problem+json' } },
        );
      }),
    );
    const { user, router, dialog } = await openReauthOnProfile();
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
  });
});
