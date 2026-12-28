import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { MemberSummary, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { server } from '@/test/setup';
import {
  AUTHENTIK,
  KEYCLOAK,
  member,
  orgAdmin,
  renderMembers,
  serveLoginProviders,
  serveMember,
  serveMembers,
} from './testing';

serveMembers();
beforeEach(() => serveLoginProviders());

const USERS = `/o/${ORG}/members/users`;
const ENDPOINT = '/api/v1/orgs/:org/members/:user/login-method';

/** The request that changes a user's login method, with the version the dialog opened with. */
const put = (username: string, body: object) => ({
  method: 'PUT',
  path: `/api/v1/orgs/${ORG}/members/${username}/login-method`,
  body: { ...body, version: 'v1' },
});

/** Answers the detail of a user, and accepts a change of their login method that makes them `after`. */
function serveChange(before: MemberSummary, after: Partial<MemberSummary>) {
  let current = before;
  serveMember(before.username, () => current);
  server.use(
    http.put(ENDPOINT, () => {
      current = { ...before, idp: undefined, version: 'v2', ...after };
      return HttpResponse.json(current);
    }),
  );
}

async function openChange(username: string, as: 'alice' | 'bob' | 'carol' = 'alice') {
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

/** bob edits users through the custom role 发版负责人 of his group 运维组, and is no organization administrator. */
function customRoleEditsUsers() {
  const release = { id: 'release-id', name: '发版负责人', builtin: false };
  const bob = member('bob', {
    roles: [{ binding_id: 'release-binding', role: release, via: { id: 'ops-id', name: '运维组' } }],
  });
  serveMember('bob', () => bob);
  server.use(
    http.get('/api/v1/orgs/:org', () =>
      HttpResponse.json<OrgAccessOutputBody>({
        slug: ORG,
        name: 'Acme',
        permissions: { 'members.users': 'edit' },
      }),
    ),
  );
}

/** The detail page as bob sees another user, once every request of the page has finished. */
async function settled(username: string) {
  const view = renderMembers(`${USERS}/${username}`, 'bob');
  expect(await shownMethod()).toBeTruthy();
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
}

describe('changing the login method of a user', () => {
  it('switches a user to a local account with a new initial password', async () => {
    serveChange(member('bob', { login_method: 'sso', idp: KEYCLOAK }), { login_method: 'local' });
    const sent = recordRequests('put', ENDPOINT);
    const { user, dialog } = await openChange('bob');

    const current = await within(dialog).findByRole('radio', { name: /Keycloak 单点登录/ });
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
    expect(sent).toEqual([]);

    await user.clear(within(dialog).getByLabelText('初始密码'));
    await user.type(within(dialog).getByLabelText('初始密码'), 'a-new-password');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 bob 的登录方式改为本地账号')).toBeTruthy();
    await waitFor(async () => expect(await shownMethod()).toBe('本地账号'));
    expect(sent).toEqual([put('bob', { login_method: 'local', password: 'a-new-password' })]);
  });

  it('switches a user to an identity provider that links them by email', async () => {
    serveChange(member('bob'), { login_method: 'sso', idp: AUTHENTIK });
    const sent = recordRequests('put', ENDPOINT);
    const { user, dialog } = await openChange('bob');

    expect(within(dialog).getByRole('radio', { name: /本地账号/ })).toHaveProperty('disabled', true);
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    expect(within(dialog).queryByLabelText('初始密码')).toBeNull();
    expect(within(dialog).getByText('下次通过 Authentik 登录时按邮箱 bob@acme.example 关联')).toBeTruthy();

    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 bob 的登录方式改为 Authentik 单点登录')).toBeTruthy();
    await waitFor(async () => expect(await shownMethod()).toBe('Authentik 单点登录'));
    expect(sent).toEqual([put('bob', { login_method: 'sso', idp: AUTHENTIK.id })]);
  });

  it('needs an email to switch to an identity provider', async () => {
    serveMember('dave', () => member('dave', { email: undefined }));
    const sent = recordRequests('put', ENDPOINT);
    const { user, dialog } = await openChange('dave');
    await user.click(within(dialog).getByRole('radio', { name: 'Keycloak 单点登录' }));
    expect(within(dialog).getByText('用户没有邮箱，身份提供方无法按邮箱关联')).toBeTruthy();
    expect(within(dialog).getByRole('button', { name: '更换' })).toHaveProperty('disabled', true);
    expect(sent).toEqual([]);
  });

  it('says why the server refused the change', async () => {
    serveMember('bob', () => member('bob'));
    // Another user waits for their first Authentik login with bob's email.
    server.use(http.put(ENDPOINT, () => problem(409, 'email_taken')));
    const { user, dialog } = await openChange('bob');
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await within(dialog).findByRole('alert')).toHaveProperty(
      'textContent',
      '已有用户以此邮箱等待通过该身份提供方首次登录',
    );
    expect(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' })).toHaveProperty('checked', true);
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

describe("an organization administrator's login method", () => {
  it('is not offered to users who edit users through a custom role', async () => {
    customRoleEditsUsers();
    serveMember('carol', () => member('carol', { roles: [orgAdmin()] }));
    await settled('carol');
    // bob may change carol's account otherwise.
    expect(screen.getByRole('button', { name: '停用用户' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });

  it('is not offered either when the role comes through a user group', async () => {
    customRoleEditsUsers();
    const group = { id: 'admins-id', name: '管理员组' };
    serveMember('dave', () => member('dave', { roles: [orgAdmin(group)], groups: [group] }));
    await settled('dave');
    expect(screen.getByRole('button', { name: '停用用户' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });

  it('stays offered to them for users who are not organization administrators', async () => {
    customRoleEditsUsers();
    serveChange(member('dave', { login_method: 'sso', idp: KEYCLOAK }), { login_method: 'local' });
    const sent = recordRequests('put', ENDPOINT);
    const { user, dialog } = await openChange('dave', 'bob');
    await user.type(within(dialog).getByLabelText('初始密码'), 'a-new-password');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 dave 的登录方式改为本地账号')).toBeTruthy();
    expect(sent).toEqual([put('dave', { login_method: 'local', password: 'a-new-password' })]);
  });

  it('is changed by another organization administrator', async () => {
    serveMember('alice', () => member('alice', { roles: [orgAdmin()] }));
    serveChange(member('carol', { roles: [orgAdmin()] }), { login_method: 'sso', idp: AUTHENTIK });
    const sent = recordRequests('put', ENDPOINT);
    const { user, dialog } = await openChange('carol');
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 carol 的登录方式改为 Authentik 单点登录')).toBeTruthy();
    expect(sent).toEqual([put('carol', { login_method: 'sso', idp: AUTHENTIK.id })]);
  });
});

describe('verifying the identity before the change', () => {
  it('asks for the password when the last verification is older than ten minutes', async () => {
    serveChange(member('bob'), { login_method: 'sso', idp: KEYCLOAK });
    server.use(http.put(ENDPOINT, () => problem(403, 'reauth_required'), { once: true }));
    const sent = recordRequests('put', ENDPOINT);
    const verified = recordRequests('post', '/api/v1/auth/reauth');
    const change = put('bob', { login_method: 'sso', idp: KEYCLOAK.id });
    const { user, dialog } = await openChange('bob');
    await user.click(within(dialog).getByRole('radio', { name: 'Keycloak 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));

    // The change waits for the verification; its dialog steps aside.
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(
      within(reauth).getByText('距上次验证已超过 10 分钟，更换 bob 的登录方式前需重新验证。'),
    ).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /更换登录方式/ })).toBeNull());
    expect(sent).toEqual([change]);

    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已将 bob 的登录方式改为 Keycloak 单点登录')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    await waitFor(async () => expect(await shownMethod()).toBe('Keycloak 单点登录'));
    expect(verified.map((r) => r.body)).toEqual([{ password: 'envark-demo' }]);
    // The refused request, then the same one again.
    expect(sent).toEqual([change, change]);
  });
});
