import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { BoundIdentity, ProvidersOutputBody, SsoStartOutputBody, User } from '@/api/gen/types.gen';
import { browser } from '@/features/entry/auth';
import { renderApp } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { account, serveMe } from '@/test/session';
import { server } from '@/test/setup';

const PASSWORD = '/api/v1/me/password';
const IDENTITY = '/api/v1/me/identities/:provider';
const REAUTH = '/api/v1/auth/reauth';

const done = () => new HttpResponse(null, { status: 204 });
const authentik: BoundIdentity = {
  id: 'authentik-id',
  name: 'Authentik',
  email: 'bob@home.example',
  bound_at: '2026-01-01T00:00:00Z',
};

function serveWays(over: Partial<ProvidersOutputBody> = {}) {
  server.use(
    http.get('/api/v1/auth/providers', () =>
      HttpResponse.json<ProvidersOutputBody>({
        password: true,
        passkey: false,
        passkey_login: false,
        email_link: false,
        providers: [
          { id: 'authentik-id', name: 'Authentik' },
          { id: 'keycloak-id', name: 'Keycloak' },
        ],
        ...over,
      }),
    ),
  );
}

/** Opens bob's settings; `over` can be changed to what the server answers later. */
async function open(over: Partial<User> = {}) {
  const bob = account('bob', over);
  serveMe(bob);
  const view = renderApp('/profile', 'bob');
  const section = await screen.findByRole('region', { name: '登录方式' });
  const tile = (name: string) => within(section).getByText(name).closest('li');
  return { ...view, bob, section, tile };
}

beforeEach(() => serveWays());
afterEach(() => {
  vi.restoreAllMocks();
});

describe('登录方式 in personal settings', () => {
  it('lists the password and every provider, bound or not', async () => {
    const { tile, section } = await open({ identities: [authentik] });
    expect(tile('密码')?.textContent).toContain('已设置');
    expect(tile('Authentik')?.textContent).toContain('bob@home.example');
    expect(tile('Keycloak')?.textContent).toContain('未绑定');
    expect(within(section).getByRole('button', { name: '解绑 Authentik' })).toBeTruthy();
    expect(within(section).getByRole('button', { name: '绑定 Keycloak' })).toBeTruthy();
  });

  it('goes to the provider to bind it, once the identity is confirmed', async () => {
    const assign = vi.spyOn(browser, 'assign').mockImplementation(() => {});
    const START = `${IDENTITY}/start`;
    server.use(
      http.post(START, () => problem(403, 'reauth_required'), { once: true }),
      http.post(START, () => HttpResponse.json<SsoStartOutputBody>({ authorization_url: 'https://idp' })),
      http.post(REAUTH, done),
    );
    const sent = recordRequests('post', START);
    const { user } = await open();
    await user.click(screen.getByRole('button', { name: '绑定 Keycloak' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    await waitFor(() => expect(assign.mock.calls).toEqual([['https://idp']]));
    const start = {
      method: 'POST',
      path: '/api/v1/me/identities/keycloak-id/start',
      body: { redirect: '/profile' },
    };
    expect(sent).toEqual([start, start]);
  });

  it('unbinds a provider after a confirmation, and says why it stays', async () => {
    server.use(
      http.delete(IDENTITY, () => problem(409, 'last_login_method'), { once: true }),
      http.delete(IDENTITY, done),
    );
    const sent = recordRequests('delete', IDENTITY);
    const { user, bob, tile } = await open({ identities: [authentik] });
    await user.click(screen.getByRole('button', { name: '解绑 Authentik' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 Authentik？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));
    expect(await within(confirm).findByText('至少保留一种登录方式')).toBeTruthy();
    bob.identities = [];
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));
    expect(await screen.findByText('已解绑 Authentik')).toBeTruthy();
    await waitFor(() => expect(tile('Authentik')?.textContent).toContain('未绑定'));
    expect(sent.map((r) => r.path)).toEqual(Array(2).fill('/api/v1/me/identities/authentik-id'));
  });

  it('sets a first password without asking for a current one', async () => {
    server.use(http.post(PASSWORD, done));
    const sent = recordRequests('post', PASSWORD);
    const { user, section } = await open({ has_password: false, identities: [authentik] });
    expect(within(section).queryByRole('button', { name: '移除密码' })).toBeNull();
    await user.click(within(section).getByRole('button', { name: '设置密码' }));
    const dialog = await screen.findByRole('dialog', { name: '设置密码' });
    expect(within(dialog).queryByLabelText('当前密码')).toBeNull();
    await user.type(within(dialog).getByLabelText('新密码'), 'a-new-password');
    await user.type(within(dialog).getByLabelText('确认新密码'), 'a-new-password');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已设置密码')).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ new: 'a-new-password' }]);
  });

  it('confirms the identity before a first password is typed', async () => {
    server.use(http.post(REAUTH, done));
    const { user } = await open({ has_password: false, totp_enabled: true, reauth_required: true });
    await user.click(screen.getByRole('button', { name: '设置密码' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(screen.queryByRole('dialog', { name: '设置密码' })).toBeNull();
    await user.type(within(reauth).getByLabelText('验证码'), '123456');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByRole('dialog', { name: '设置密码' })).toBeTruthy();
  });

  it('removes the password, but not an instance administrator’s', async () => {
    server.use(http.delete(PASSWORD, done));
    const sent = recordRequests('delete', PASSWORD);
    const { user, unmount } = await open({ identities: [authentik] });
    await user.click(screen.getByRole('button', { name: '移除密码' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除密码？' });
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    expect(await screen.findByText('已移除密码')).toBeTruthy();
    expect(sent).toHaveLength(1);
    unmount();

    await open({ identities: [authentik], is_instance_admin: true });
    expect(screen.getByRole('button', { name: '修改密码' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '移除密码' })).toBeNull();
  });

  it('marks methods the instance has turned off, which can still be given up', async () => {
    serveWays({ password: false, providers: [] });
    const { tile, section } = await open({ identities: [authentik] });
    expect(tile('密码')?.textContent).toContain('已停用');
    expect(tile('Authentik')?.textContent).toContain('已停用');
    expect(within(section).queryByRole('button', { name: '修改密码' })).toBeNull();
    expect(within(section).getByRole('button', { name: '解绑 Authentik' })).toBeTruthy();
    expect(within(section).queryByText('Keycloak')).toBeNull();
  });

  it('sends whoever cannot confirm their identity to the login', async () => {
    server.use(http.post(`${IDENTITY}/start`, () => problem(403, 'reauth_required')));
    const { user, router } = await open({ has_password: false });
    await user.click(screen.getByRole('button', { name: '绑定 Keycloak' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.click(within(reauth).getByRole('button', { name: '重新登录' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ redirect: '/profile' });
  });
});
