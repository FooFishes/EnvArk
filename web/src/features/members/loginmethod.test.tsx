import { screen, waitFor, within } from '@testing-library/react';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { setLoginIdp, ssoState } from '@/mocks/sso';
import { server } from '@/test/setup';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;

function fixture(name: string) {
  const user = db.users.find((u) => u.username === name);
  const authentik = ssoState().idps.find((p) => p.name === 'Authentik');
  const keycloak = ssoState().idps.find((p) => p.name === 'Keycloak');
  if (!user || !authentik || !keycloak) throw new Error('missing fixture');
  return { user, authentik, keycloak };
}

/** Records the bodies sent to the login method endpoint, then lets the mock answer. */
function capture() {
  const posted: unknown[] = [];
  server.use(
    http.put('/api/v1/orgs/:org/members/:user/login-method', async ({ request }) => {
      posted.push(await request.clone().json());
      return undefined;
    }),
  );
  return posted;
}

async function openChange(username: string, as: 'alice' | 'carol' = 'alice') {
  const view = renderMembers(`${USERS}/${username}`, as);
  await view.user.click(await screen.findByRole('button', { name: '更换登录方式' }, { timeout: 3000 }));
  const dialog = await screen.findByRole('dialog', { name: /更换登录方式/ });
  return { ...view, dialog };
}

/** The login method the detail page shows. */
async function shownMethod() {
  const label = await screen.findByText('登录方式', { selector: 'dt' }, { timeout: 3000 });
  return label.nextElementSibling?.firstElementChild?.textContent;
}

describe('changing the login method of a user', () => {
  it('switches a user to a local account with a new initial password', async () => {
    const { user: bob, keycloak } = fixture('bob');
    setLoginIdp(bob.id, keycloak.id);
    const posted = capture();
    const { user, dialog } = await openChange('bob');

    const current = within(dialog).getByRole('radio', { name: /Keycloak 单点登录/ });
    expect(current).toHaveProperty('disabled', true);
    expect(within(dialog).getByText('当前')).toBeTruthy();
    expect(within(dialog).getByRole('radio', { name: '本地账号' })).toHaveProperty('checked', true);
    expect(
      within(dialog).getByText('bob 已登录的浏览器与命令行都将退出，身份、用户组与路径策略保留。'),
    ).toBeTruthy();

    // A new initial password is required.
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await within(dialog).findByText('密码至少 10 位')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('初始密码'), 'short');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await within(dialog).findByText('密码至少 10 位')).toBeTruthy();
    expect(posted).toHaveLength(0);

    await user.clear(within(dialog).getByLabelText('初始密码'));
    await user.type(within(dialog).getByLabelText('初始密码'), 'a-new-password');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 bob 的登录方式改为本地账号')).toBeTruthy();
    await waitFor(async () => expect(await shownMethod()).toBe('本地账号'));

    expect(posted).toEqual([{ login_method: 'local', password: 'a-new-password' }]);
    expect(ssoState().logins[bob.id]).toBeUndefined();
    expect(bob.password).toBe('a-new-password');
    expect(db.audit[0]).toMatchObject({
      action: 'member.login_method_change',
      resource: 'bob',
      detail: { from_method: 'sso', from_idp: 'Keycloak', to_method: 'local' },
    });
  });

  it('switches a user to an identity provider that links them by email', async () => {
    const { user: bob, authentik } = fixture('bob');
    const posted = capture();
    const { user, dialog } = await openChange('bob');

    expect(within(dialog).getByRole('radio', { name: /本地账号/ })).toHaveProperty('disabled', true);
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    expect(within(dialog).queryByLabelText('初始密码')).toBeNull();
    expect(within(dialog).getByText('下次通过 Authentik 登录时按邮箱 bob@acme.example 关联')).toBeTruthy();

    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 bob 的登录方式改为 Authentik 单点登录')).toBeTruthy();
    await waitFor(async () => expect(await shownMethod()).toBe('Authentik 单点登录'));

    expect(posted).toEqual([{ login_method: 'sso', idp: authentik.id }]);
    expect(ssoState().logins[bob.id]).toBe(authentik.id);
    expect(bob.password).toBe('');
  });

  it('needs an email to switch to an identity provider', async () => {
    const posted = capture();
    const { user, dialog } = await openChange('dave');
    await user.click(within(dialog).getByRole('radio', { name: 'Keycloak 单点登录' }));
    expect(within(dialog).getByText('用户没有邮箱，身份提供方无法按邮箱关联')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: '更换' })).toHaveProperty('disabled', true);
    expect(posted).toHaveLength(0);
  });

  it('says why the server refused the change', async () => {
    const { user: bob, authentik } = fixture('bob');
    const { user: carol } = fixture('carol');
    // carol waits for her first Authentik login with bob's email.
    carol.email = bob.email;
    setLoginIdp(carol.id, authentik.id);
    const { user, dialog } = await openChange('bob');
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      '已有用户以此邮箱等待通过该身份提供方首次登录',
    );
    expect(ssoState().logins[bob.id]).toBeUndefined();
  });

  it('is not offered on your own page', async () => {
    renderMembers(`${USERS}/alice`);
    expect(await shownMethod()).toBe('本地账号');
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });

  it('is not offered to users who may only view users', async () => {
    renderMembers(`${USERS}/bob`, 'carol');
    expect(await shownMethod()).toBe('本地账号');
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });
});
