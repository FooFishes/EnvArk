import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { ApiError } from '@/api/client';
import { changeMemberLoginMethod } from '@/api/gen/sdk.gen';
import type { ChangeLoginMethodInputBody, OrgAccessOutputBody } from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { db, markVerified } from '@/mocks/handlers';
import { memberId, settingsOf, st, syncRoles, userByName } from '@/mocks/membersDb';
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

/**
 * bob edits users through the custom role 发版负责人 of his group 运维组, and carol is an
 * organization administrator. The caller's permissions follow their roles, as on the server.
 */
function customRoleEditsUsers() {
  const release = st().roles.find((r) => r.name === '发版负责人');
  const { user: carol } = fixture('carol');
  if (!release) throw new Error('missing fixture');
  release.permissions.items['members.users'] = 'edit';
  st().bindings.push({
    id: memberId(),
    builtin: 'org_admin',
    roleId: null,
    subjectType: 'user',
    subjectId: carol.id,
  });
  syncRoles();
  server.use(
    http.get('/api/v1/orgs/:org', () => {
      const caller = userByName(localStorage.getItem('envark.mock.session') ?? '');
      return HttpResponse.json<OrgAccessOutputBody>({
        slug: ORG,
        name: db.org.name,
        permissions: settingsOf(caller?.id ?? ''),
      });
    }),
  );
}

/** dave holds organization administrator through the user group 管理员组. */
function adminThroughGroup() {
  const { user: dave } = fixture('dave');
  const admins = memberId();
  st().groups.push({
    id: admins,
    name: '管理员组',
    description: '',
    members: [{ userId: dave.id, addedAt: new Date().toISOString() }],
  });
  st().bindings.push({
    id: memberId(),
    builtin: 'org_admin',
    roleId: null,
    subjectType: 'group',
    subjectId: admins,
  });
  syncRoles();
}

/** The detail page as one user sees another, once every request of the page has finished. */
async function settled(username: string, as: 'alice' | 'bob') {
  const view = renderMembers(`${USERS}/${username}`, as);
  expect(await shownMethod()).toBeTruthy();
  await waitFor(() => expect(view.queryClient.isFetching()).toBe(0));
  return view;
}

/** What the mock server answers a login method change with, called directly. */
async function answer(as: string, username: string, body: ChangeLoginMethodInputBody) {
  localStorage.setItem('envark.mock.session', as);
  try {
    await changeMemberLoginMethod({ path: { org: ORG, user: username }, body });
    return 'ok';
  } catch (err) {
    return err instanceof ApiError ? `${err.status} ${err.code}` : String(err);
  }
}

describe('changing the login method of a user', () => {
  // alice proved her identity a moment ago.
  beforeEach(() => markVerified());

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

    // The change carries the version the dialog opened with.
    expect(posted).toEqual([
      { login_method: 'local', password: 'a-new-password', version: expect.any(String) },
    ]);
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

    expect(posted).toEqual([{ login_method: 'sso', idp: authentik.id, version: expect.any(String) }]);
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

describe("an organization administrator's login method", () => {
  it('is not offered to users who edit users through a custom role', async () => {
    customRoleEditsUsers();
    await settled('carol', 'bob');
    // bob may change carol's account otherwise.
    expect(screen.getByRole('button', { name: '停用用户' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });

  it('is not offered either when the role comes through a user group', async () => {
    customRoleEditsUsers();
    adminThroughGroup();
    await settled('dave', 'bob');
    expect(screen.getByRole('button', { name: '停用用户' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });

  it('stays offered to them for users who are not organization administrators', async () => {
    customRoleEditsUsers();
    markVerified();
    const { user: dave, keycloak } = fixture('dave');
    setLoginIdp(dave.id, keycloak.id);
    const { user, dialog } = await openChange('dave', 'bob');
    await user.type(within(dialog).getByLabelText('初始密码'), 'a-new-password');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 dave 的登录方式改为本地账号')).toBeTruthy();
    expect(dave.password).toBe('a-new-password');
  });

  it('is changed by another organization administrator', async () => {
    customRoleEditsUsers();
    markVerified();
    const { user: carol, authentik } = fixture('carol');
    const { user, dialog } = await openChange('carol');
    await user.click(within(dialog).getByRole('radio', { name: 'Authentik 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已将 carol 的登录方式改为 Authentik 单点登录')).toBeTruthy();
    expect(ssoState().logins[carol.id]).toBe(authentik.id);
  });

  it('is refused by the server to a custom role, before asking to verify the identity', async () => {
    customRoleEditsUsers();
    const toLocal: ChangeLoginMethodInputBody = { login_method: 'local', password: 'bob-knows-this' };
    expect(await answer('bob', 'carol', toLocal)).toBe('403 forbidden');
    // dave is no organization administrator: bob goes on to the verification.
    expect(await answer('bob', 'dave', toLocal)).toBe('403 reauth_required');
    markVerified();
    expect(await answer('bob', 'carol', toLocal)).toBe('403 forbidden');
    expect(await answer('bob', 'dave', toLocal)).toBe('409 login_method_unchanged');
    adminThroughGroup();
    expect(await answer('bob', 'dave', toLocal)).toBe('403 forbidden');
    expect(fixture('carol').user.password).toBe('envark-demo');
  });
});

describe('verifying the identity before the change', () => {
  it('asks for the password when the last verification is older than ten minutes', async () => {
    const { user: bob, keycloak } = fixture('bob');
    const posted = capture();
    const { user, dialog } = await openChange('bob');
    await user.click(within(dialog).getByRole('radio', { name: 'Keycloak 单点登录' }));
    await user.click(within(dialog).getByRole('button', { name: '更换' }));

    // The change waits for the verification; its dialog steps aside.
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(
      within(reauth).getByText('距上次验证已超过 10 分钟，更换 bob 的登录方式前需重新验证。'),
    ).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /更换登录方式/ })).toBeNull());
    expect(ssoState().logins[bob.id]).toBeUndefined();

    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已将 bob 的登录方式改为 Keycloak 单点登录')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    await waitFor(async () => expect(await shownMethod()).toBe('Keycloak 单点登录'));
    expect(ssoState().logins[bob.id]).toBe(keycloak.id);
    // The refused request, then the same one again.
    const body = { login_method: 'sso', idp: keycloak.id, version: expect.any(String) };
    expect(posted).toEqual([body, body]);
  });
});
