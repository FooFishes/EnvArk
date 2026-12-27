import { screen, within } from '@testing-library/react';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';
import { setLoginIdp, ssoState } from '@/mocks/sso';
import { server } from '@/test/setup';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;

async function openAdd() {
  const view = renderMembers(USERS);
  await view.user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
  const dialog = await screen.findByRole('dialog', { name: '添加用户' });
  await view.user.click(within(dialog).getByRole('button', { name: '直接新建账号' }));
  return { ...view, dialog };
}

describe('login method of a user', () => {
  it('adds a user who logs in through an identity provider', async () => {
    const posted: unknown[] = [];
    server.use(
      http.post('/api/v1/orgs/:org/members', async ({ request }) => {
        posted.push(await request.clone().json());
        return undefined;
      }),
    );
    const { user, dialog } = await openAdd();
    const local = await within(dialog).findByRole('button', { name: '本地账号' });
    expect(local.getAttribute('aria-pressed')).toBe('true');
    await user.click(within(dialog).getByRole('button', { name: 'Authentik 单点登录' }));
    expect(within(dialog).queryByLabelText('初始密码')).toBeNull();

    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'grace');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('单点登录用户需填写邮箱')).toBeTruthy();
    expect(posted).toHaveLength(0);

    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'grace@example.com');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加用户 grace')).toBeTruthy();
    const authentik = ssoState().idps.find((p) => p.name === 'Authentik');
    expect(posted[0]).toEqual(
      expect.objectContaining({ username: 'grace', login_method: 'sso', idp: authentik?.id }),
    );
    expect(posted[0]).not.toHaveProperty('password');
    const grace = db.users.find((u) => u.username === 'grace');
    expect(grace && ssoState().logins[grace.id]).toBe(authentik?.id);
  });

  it('refuses a second user waiting for the same email at a provider', async () => {
    const bob = db.users.find((u) => u.username === 'bob');
    const authentik = ssoState().idps.find((p) => p.name === 'Authentik');
    if (!bob || !authentik) throw new Error('missing fixture');
    setLoginIdp(bob.id, authentik.id);
    const { user, dialog } = await openAdd();
    await user.click(await within(dialog).findByRole('button', { name: 'Authentik 单点登录' }));
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'bob2');
    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), bob.email ?? '');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('已有用户以此邮箱等待通过该身份提供方首次登录')).toBeTruthy();
  });

  it('shows how a user logs in', async () => {
    const bob = db.users.find((u) => u.username === 'bob');
    const keycloak = ssoState().idps.find((p) => p.name === 'Keycloak');
    if (!bob || !keycloak) throw new Error('missing fixture');
    setLoginIdp(bob.id, keycloak.id);
    renderMembers(`${USERS}/bob`);
    const label = await screen.findByText('登录方式', {}, { timeout: 3000 });
    expect(label.nextElementSibling?.firstElementChild?.textContent).toBe('Keycloak 单点登录');
  });

  it('says a local account is local', async () => {
    renderMembers(`${USERS}/alice`);
    const label = await screen.findByText('登录方式', {}, { timeout: 3000 });
    expect(label.nextElementSibling?.firstElementChild?.textContent).toBe('本地账号');
  });
});
