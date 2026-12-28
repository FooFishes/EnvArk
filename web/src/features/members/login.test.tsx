import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { recordRequests, validationFailed } from '@/test/requests';
import { server } from '@/test/setup';
import {
  AUTHENTIK,
  KEYCLOAK,
  member,
  renderMembers,
  serveLoginProviders,
  serveMember,
  serveMembers,
} from './testing';

serveMembers();
beforeEach(() => serveLoginProviders());

const USERS = `/o/${ORG}/members/users`;
const ENDPOINT = '/api/v1/orgs/:org/members';

async function openAdd() {
  const view = renderMembers(USERS);
  await view.user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
  const dialog = await screen.findByRole('dialog', { name: '添加用户' });
  await view.user.click(within(dialog).getByRole('button', { name: '直接新建账号' }));
  return { ...view, dialog };
}

describe('login method of a user', () => {
  it('adds a user who logs in through an identity provider', async () => {
    server.use(
      http.post(ENDPOINT, () =>
        HttpResponse.json(member('grace', { login_method: 'sso', idp: AUTHENTIK }), { status: 201 }),
      ),
    );
    const sent = recordRequests('post', ENDPOINT);
    const { user, dialog } = await openAdd();
    const local = await within(dialog).findByRole('button', { name: '本地账号' });
    expect(local.getAttribute('aria-pressed')).toBe('true');
    await user.click(within(dialog).getByRole('button', { name: 'Authentik 单点登录' }));
    expect(within(dialog).queryByLabelText('初始密码')).toBeNull();

    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'grace');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('单点登录用户需填写邮箱')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'grace@example.com');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加用户 grace')).toBeTruthy();
    // No password goes with it.
    expect(sent).toEqual([
      {
        method: 'POST',
        path: `/api/v1/orgs/${ORG}/members`,
        body: {
          username: 'grace',
          email: 'grace@example.com',
          login_method: 'sso',
          idp: AUTHENTIK.id,
        },
      },
    ]);
  });

  it('refuses a second user waiting for the same email at a provider', async () => {
    server.use(http.post(ENDPOINT, () => validationFailed({ location: 'body.email', code: 'email_taken' })));
    const { user, dialog } = await openAdd();
    await user.click(await within(dialog).findByRole('button', { name: 'Authentik 单点登录' }));
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'bob2');
    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'bob@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('已有用户以此邮箱等待通过该身份提供方首次登录')).toBeTruthy();
    expect(within(dialog).getByRole('textbox', { name: '用户名' })).toHaveProperty('value', 'bob2');
  });

  it('shows how a user logs in', async () => {
    serveMember('bob', () => member('bob', { login_method: 'sso', idp: KEYCLOAK }));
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
