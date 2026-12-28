import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { OrgAccessOutputBody } from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { recordRequests, validationFailed } from '@/test/requests';
import { server } from '@/test/setup';
import { AUTHENTIK, KEYCLOAK, member, orgAdmin, renderMembers, serveMember, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;
const MEMBERS = '/api/v1/orgs/:org/members';
const PASSWORD = `${MEMBERS}/:user/password`;
const slow = { timeout: 3000 };

async function openAdd() {
  const view = renderMembers(USERS);
  await view.user.click(await screen.findByRole('button', { name: '添加用户' }, slow));
  const dialog = await screen.findByRole('dialog', { name: '添加用户' });
  await view.user.click(within(dialog).getByRole('button', { name: '直接新建账号' }));
  return { ...view, dialog };
}

/** The login methods the detail page shows. */
async function shownMethods() {
  const label = await screen.findByText('登录方式', { selector: 'dt' }, slow);
  return label.nextElementSibling?.firstElementChild?.textContent;
}

describe('adding an account', () => {
  it('needs an email when there is no initial password', async () => {
    server.use(
      http.post(MEMBERS, () => HttpResponse.json(member('grace', { has_password: false }), { status: 201 })),
    );
    const sent = recordRequests('post', MEMBERS);
    const { user, dialog } = await openAdd();
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'grace');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('没有初始密码时需填写邮箱')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'grace@example.com');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加用户 grace')).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ username: 'grace', email: 'grace@example.com' }]);
  });

  it('says that another account has the email', async () => {
    server.use(http.post(MEMBERS, () => validationFailed({ location: 'body.email', code: 'email_taken' })));
    const { user, dialog } = await openAdd();
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'bob2');
    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'bob@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('此邮箱已被其他账号使用')).toBeTruthy();
    expect(within(dialog).getByRole('textbox', { name: '用户名' })).toHaveProperty('value', 'bob2');
  });
});

describe('the login methods of a user', () => {
  it('lists the password and every provider', async () => {
    serveMember('bob', () => member('bob', { identities: [AUTHENTIK, KEYCLOAK] }));
    renderMembers(`${USERS}/bob`);
    expect(await shownMethods()).toBe('密码AuthentikKeycloak');
  });

  it('says when the user has not logged in yet', async () => {
    serveMember('bob', () => member('bob', { has_password: false }));
    renderMembers(`${USERS}/bob`);
    expect(await shownMethods()).toBe('尚未登录');
    expect(screen.getByRole('button', { name: '设置密码' })).toBeTruthy();
  });
});

describe('resetting a password', () => {
  /** bob edits users through a custom role, and is no organization administrator. */
  function customRoleEditsUsers() {
    const release = { id: 'release-id', name: '发版负责人', builtin: false };
    serveMember('bob', () => member('bob', { roles: [{ binding_id: 'release-binding', role: release }] }));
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

  it('sets the new password after the identity is confirmed', async () => {
    serveMember('bob', () => member('bob'));
    server.use(
      http.post('/api/v1/auth/reauth', () => new HttpResponse(null, { status: 204 })),
      http.put(PASSWORD, () => HttpResponse.json(member('bob'))),
    );
    const sent = recordRequests('put', PASSWORD);
    const { user } = renderMembers(`${USERS}/bob`);
    await user.click(await screen.findByRole('button', { name: '重设密码' }, slow));
    // The mock login is not recent: the identity comes before the form.
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(screen.queryByRole('dialog', { name: /重设密码/ })).toBeNull();
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    const dialog = await screen.findByRole('dialog', { name: /重设密码/ });
    await user.type(within(dialog).getByLabelText('新密码'), 'short');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('密码至少 10 位')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.type(within(dialog).getByLabelText('新密码'), '-but-longer');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已重设 bob 的密码')).toBeTruthy();
    expect(sent).toEqual([
      {
        method: 'PUT',
        path: `/api/v1/orgs/${ORG}/members/bob/password`,
        body: { password: 'short-but-longer' },
      },
    ]);
  });

  it('is not offered on your own page, nor to users who may only view users', async () => {
    const own = renderMembers(`${USERS}/alice`);
    expect(await shownMethods()).toBe('密码');
    expect(screen.queryByRole('button', { name: '重设密码' })).toBeNull();
    await waitFor(() => expect(own.queryClient.isFetching()).toBe(0));
    own.unmount();
    renderMembers(`${USERS}/bob`, 'carol');
    expect(await shownMethods()).toBe('密码');
    expect(screen.queryByRole('button', { name: '重设密码' })).toBeNull();
  });

  it.each([
    ['granted to them', undefined],
    ['through a user group', { id: 'admins-id', name: '管理员组' }],
  ])('of an organization administrator (%s) is not for a custom role', async (_, group) => {
    customRoleEditsUsers();
    serveMember('carol', () => member('carol', { roles: [orgAdmin(group)] }));
    const view = renderMembers(`${USERS}/carol`, 'bob');
    expect(await shownMethods()).toBe('密码');
    await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
    // bob may change carol's account otherwise.
    expect(screen.getByRole('button', { name: '停用用户' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '重设密码' })).toBeNull();
  });

  it('of an organization administrator is offered to another one', async () => {
    serveMember('alice', () => member('alice', { roles: [orgAdmin()] }));
    serveMember('carol', () => member('carol', { roles: [orgAdmin()] }));
    renderMembers(`${USERS}/carol`);
    expect(await screen.findByRole('button', { name: '重设密码' }, slow)).toBeTruthy();
  });
});
