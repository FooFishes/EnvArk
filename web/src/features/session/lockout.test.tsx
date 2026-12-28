import { screen, waitFor, within } from '@testing-library/react';
import { http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { stubPasskeys } from '@/test/passkeys';
import { problem, recordRequests } from '@/test/requests';
import { account, passkeyPrompt, serveMe, session } from '@/test/session';
import { server } from '@/test/setup';

const REAUTH = '/api/v1/auth/reauth';
const LOCKED = '验证失败次数过多，已退出登录，15 分钟内不能登录';

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** The failure that reaches the limit: the account is locked and the session ends. */
function lockAtReauth() {
  server.use(
    http.post(REAUTH, () => {
      session.end();
      return problem(429, 'account_locked');
    }),
  );
  return recordRequests('post', REAUTH);
}

/** carol starts removing her authenticator app; the server wants her identity confirmed first. */
async function openReauthOnProfile() {
  server.use(http.delete('/api/v1/me/totp', () => problem(403, 'reauth_required')));
  const view = renderApp('/profile', 'carol');
  await view.user.click(await screen.findByRole('button', { name: '解绑' }));
  const confirm = await screen.findByRole('alertdialog', { name: '解绑 TOTP？' });
  await view.user.click(within(confirm).getByRole('button', { name: '解绑' }));
  const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
  return { ...view, dialog };
}

describe('重新验证身份 failing too often', () => {
  it('ends the login and says why on the login page', async () => {
    const sent = lockAtReauth();
    server.use(http.post('/api/v1/auth/login', () => problem(429, 'rate_limited')));
    const { user, router, dialog } = await openReauthOnProfile();
    await user.type(within(dialog).getByLabelText('密码'), 'wrong-password');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: '/profile', locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
    expect(sent).toEqual([{ method: 'POST', path: REAUTH, body: { password: 'wrong-password' } }]);

    // The account stays locked, even with the right password.
    await user.type(screen.getByLabelText('用户名或邮箱'), 'carol');
    await user.type(screen.getByLabelText('密码'), 'right-password');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByText('尝试次数过多，稍后再试')).toBeTruthy();
    expect(screen.queryByText(LOCKED)).toBeNull();
  });

  it('refuses while the account is locked, and the login stays', async () => {
    server.use(http.post(REAUTH, () => problem(429, 'rate_limited')));
    const { user, router, dialog } = await openReauthOnProfile();
    await user.type(within(dialog).getByLabelText('密码'), 'right-password');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));
    expect(await within(dialog).findByText('尝试次数过多，稍后再试')).toBeTruthy();
    expect(router.state.location.pathname).toBe('/profile');
  });

  it('ends the login from the dialog before a large deletion too', async () => {
    lockAtReauth();
    server.use(http.delete('/api/v1/instance/idps/:id', () => problem(403, 'reauth_required')));
    const { user, router } = renderApp(`/o/${ORG}/instance/idp`);
    await user.click(await screen.findByRole('button', { name: '移除 Keycloak' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除身份提供方 Keycloak？' });
    await user.type(within(confirm).getByLabelText('输入 Keycloak 以确认'), 'Keycloak');
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'wrong-password');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: `/o/${ORG}/instance/idp`, locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
  });

  it('ends the login when a Passkey answer reaches the limit', async () => {
    const id = stubPasskeys().register();
    serveMe(account('carol', { totp_enabled: true, passkey_enabled: true }));
    server.use(http.post('/api/v1/auth/reauth/passkey/start', () => passkeyPrompt(id)));
    const sent = lockAtReauth();
    const { user, router, dialog } = await openReauthOnProfile();
    await user.click(await within(dialog).findByRole('button', { name: '使用 Passkey 验证' }));

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: '/profile', locked: true });
    expect((await screen.findByRole('alert')).textContent).toBe(LOCKED);
    expect(sent.map((r) => r.body)).toEqual([{ passkey: expect.objectContaining({ id }) }]);
  });
});
