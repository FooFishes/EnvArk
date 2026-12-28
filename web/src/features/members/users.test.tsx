import { createEvent, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type {
  CreateInvitationInputBody,
  Invitation,
  InvitationOutputBody,
  InvitationsOutputBody,
} from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { account, serveMe } from '@/test/session';
import { server } from '@/test/setup';
import { member, renderMembers, serveMember, serveMembers } from './testing';

serveMembers();

const USERS = `/o/${ORG}/members/users`;

/** The usernames the table links to, in order. */
function listed(): string[] {
  return Array.from(document.querySelectorAll('a[href*="/members/users/"]')).map(
    (a) => a.getAttribute('href')?.split('/').pop() ?? '',
  );
}

describe('user list', () => {
  it('filters by text and by 两步验证 and 状态', async () => {
    const { user, router } = renderMembers(USERS);
    const all = await screen.findByRole('button', { name: '全部（4）' }, { timeout: 3000 });
    expect(all.getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('button', { name: '已停用（0）' })).toBeTruthy();
    expect(listed()).toEqual(['alice', 'bob', 'carol', 'dave']);

    await user.click(screen.getByRole('button', { name: '未绑定两步验证（3）' }));
    await waitFor(() => expect(router.state.location.search).toEqual({ filter: 'no_mfa' }));
    expect(listed()).toEqual(['alice', 'bob', 'dave']);

    // The counts follow the text filter.
    await user.type(screen.getByRole('textbox', { name: '筛选用户' }), 'da');
    expect(await screen.findByRole('button', { name: '全部（1）' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '未绑定两步验证（1）' })).toBeTruthy();
    expect(listed()).toEqual(['dave']);
  });

  it('adds a user with a group', async () => {
    const posted = recordRequests('post', '/api/v1/orgs/:org/members');
    const { user } = renderMembers(USERS);
    await user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '直接新建账号' }));
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'erin');
    await user.type(within(dialog).getByLabelText('初始密码'), 'short');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('密码至少 10 位')).toBeTruthy();
    expect(posted).toHaveLength(0);

    await user.clear(within(dialog).getByLabelText('初始密码'));
    await user.type(within(dialog).getByLabelText('初始密码'), 'long-enough-1');
    await user.click(within(dialog).getByRole('button', { name: '加入用户组' }));
    await user.click(await screen.findByRole('menuitem', { name: /后端组/ }));
    expect(within(dialog).getByText('后端组')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '添加' }));

    expect(await screen.findByText('已添加用户 erin')).toBeTruthy();
    expect(posted).toHaveLength(1);
    expect(posted[0]).toMatchObject({
      path: `/api/v1/orgs/${ORG}/members`,
      body: { username: 'erin', password: 'long-enough-1', groups: [expect.any(String)] },
    });
    expect(await screen.findByRole('button', { name: '全部（5）' })).toBeTruthy();
    expect(listed()).toContain('erin');
  });

  it('reports a taken username at the field', async () => {
    const { user } = renderMembers(USERS);
    await user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '直接新建账号' }));
    await user.type(within(dialog).getByRole('textbox', { name: '用户名' }), 'bob');
    await user.type(within(dialog).getByLabelText('初始密码'), 'long-enough-1');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('用户名已被占用；如果是同一人，改为邀请已有账号')).toBeTruthy();
  });
});

describe('user detail', () => {
  it('disables another user after confirming', async () => {
    const { user } = renderMembers(`${USERS}/bob`);
    await user.click(await screen.findByRole('button', { name: '停用用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('alertdialog', { name: '停用用户 bob？' });
    await user.click(within(dialog).getByRole('button', { name: '停用用户' }));
    expect(await screen.findByText('已停用用户 bob')).toBeTruthy();
    expect(await screen.findByRole('button', { name: '启用用户' })).toBeTruthy();
    expect(screen.getAllByText('已停用').length).toBeGreaterThan(0);
  });

  it('offers no way to disable yourself', async () => {
    renderMembers(`${USERS}/alice`);
    expect(await screen.findByRole('heading', { name: 'alice' }, { timeout: 3000 })).toBeTruthy();
    expect((await screen.findAllByText('用户自身')).length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: '停用用户' })).toBeNull();
    expect(screen.queryByRole('button', { name: '启用用户' })).toBeNull();
  });

  it('refuses to revoke the last 组织管理员', async () => {
    const { user } = renderMembers(`${USERS}/alice`);
    await screen.findByRole('heading', { name: 'alice' }, { timeout: 3000 });
    const revoke = await screen.findAllByRole('button', { name: '收回' });
    expect(revoke).toHaveLength(1);
    await user.click(revoke[0] as HTMLElement);
    const dialog = await screen.findByRole('alertdialog', { name: '收回身份 组织管理员？' });
    await user.click(within(dialog).getByRole('button', { name: '收回' }));
    expect(await within(dialog).findByText('操作后组织中将没有可登录的组织管理员')).toBeTruthy();
  });

  it('shows the menus the user reaches in the console', async () => {
    renderMembers(`${USERS}/bob`);
    const label = await screen.findByText('Web 控制台中可见的菜单', {}, { timeout: 3000 });
    const block = label.parentElement as HTMLElement;
    expect(within(block).getByText('密钥')).toBeTruthy();
    expect(within(block).queryByText('成员与权限')).toBeNull();
    // bob is in 后端组 and 运维组; the path policies list both sources.
    expect(screen.getAllByText('后端组').length).toBeGreaterThan(0);
    expect(screen.getAllByText('运维组').length).toBeGreaterThan(0);
  });
});

describe('read-only member pages', () => {
  it.each(['users', 'groups', 'policies'])('marks %s read-only for an auditor', async (page) => {
    renderMembers(`/o/${ORG}/members/${page}`, 'carol');
    expect(await screen.findByText('只读', undefined, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^(添加用户|新建用户组)$/ })).toBeNull();
  });
});

describe('new group', () => {
  it('leaves Enter to an input method that is composing a member', async () => {
    const { user } = renderMembers(`/o/${ORG}/members/groups`);
    await user.click(await screen.findByRole('button', { name: '新建用户组' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog', { name: '新建用户组' });
    const box = within(dialog).getByPlaceholderText('输入用户名') as HTMLInputElement;
    await user.type(box, 'bob');
    // Safari marks the key only by its code, 229.
    for (const [name, value] of [
      ['isComposing', true],
      ['keyCode', 229],
    ] as const) {
      const event = createEvent.keyDown(box, { key: 'Enter' });
      Object.defineProperty(event, name, { value });
      fireEvent(box, event);
      expect(box.value).toBe('bob');
    }
    await user.keyboard('{Enter}');
    await waitFor(() => expect(box.value).toBe(''));
    expect(within(dialog).getByText('bob')).toBeTruthy();
  });
});

describe('invitations', () => {
  const INVITATIONS = '/api/v1/orgs/:org/invitations';

  /** Serves invitations by email. A server that cannot send mail answers with the token of the link. */
  function serveInvitations({ mail }: { mail: boolean }) {
    const invitations: Invitation[] = [];
    const sent = (i: Invitation): InvitationOutputBody =>
      mail ? { ...i, mail_sent: true } : { ...i, mail_sent: false, token: 'link-token' };
    server.use(
      http.get(INVITATIONS, () => HttpResponse.json<InvitationsOutputBody>({ invitations })),
      http.post<never, CreateInvitationInputBody>(INVITATIONS, async ({ request }) => {
        const invitation: Invitation = {
          id: 'judy-invitation',
          email: (await request.json()).email,
          roles: [],
          groups: [],
          invited_by: 'alice',
          created_at: '2026-12-01T00:00:00Z',
          expires_at: '2099-01-01T00:00:00Z',
        };
        invitations.push(invitation);
        return HttpResponse.json<InvitationOutputBody>(sent(invitation), { status: 201 });
      }),
      http.post(`${INVITATIONS}/judy-invitation/resend`, () =>
        HttpResponse.json<InvitationOutputBody>(sent(invitations[0] as Invitation)),
      ),
    );
    return {
      created: recordRequests('post', INVITATIONS),
      resent: recordRequests('post', `${INVITATIONS}/:invitation/resend`),
    };
  }

  it('invites by email unless another way is chosen', async () => {
    const { created, resent } = serveInvitations({ mail: true });
    const { user } = renderMembers(USERS);
    await user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    const mail = within(dialog).getByRole('button', { name: '邮件邀请' });
    expect(mail.getAttribute('aria-pressed')).toBe('true');
    await user.click(within(dialog).getByRole('button', { name: '发送邀请' }));
    expect(await within(dialog).findByText('邮箱不能为空')).toBeTruthy();
    expect(created).toEqual([]);
    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'judy@partner.example');
    await user.click(within(dialog).getByRole('button', { name: '发送邀请' }));

    expect(await screen.findByText('已邀请 judy@partner.example')).toBeTruthy();
    expect(created).toHaveLength(1);
    expect(created[0]?.body).toMatchObject({ email: 'judy@partner.example' });
    const box = await screen.findByRole('region', { name: '等待接受的邀请' });
    await user.click(await within(box).findByRole('button', { name: '重新发送给 judy@partner.example' }));
    expect(await screen.findByText('已重新发送给 judy@partner.example')).toBeTruthy();
    expect(resent.map((r) => r.path)).toEqual([`/api/v1/orgs/${ORG}/invitations/judy-invitation/resend`]);
    expect(screen.queryByText(/\/invite\//)).toBeNull();
  });

  it('shows the link when no mail can be sent', async () => {
    serveInvitations({ mail: false });
    const { user } = renderMembers(USERS);
    await user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    await user.type(within(dialog).getByRole('textbox', { name: '邮箱' }), 'judy@partner.example');
    await user.click(within(dialog).getByRole('button', { name: '发送邀请' }));

    const shown = await screen.findByRole('dialog', { name: '邀请邮件没有发出' });
    expect(within(shown).getByText(/\/invite\/link-token$/)).toBeTruthy();
    await user.click(within(shown).getByRole('button', { name: '完成' }));
    await waitFor(() => expect(screen.queryByText(/\/invite\//)).toBeNull());
  });

  it('invites an existing account and withdraws the invitation', async () => {
    const { user } = renderMembers(USERS);
    await user.click(await screen.findByRole('button', { name: '添加用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '邀请已有账号' }));
    expect(within(dialog).queryByLabelText('初始密码')).toBeNull();
    const name = within(dialog).getByRole('textbox', { name: '用户名' });
    await user.type(name, 'nobody');
    await user.click(within(dialog).getByRole('button', { name: '发送邀请' }));
    expect(await within(dialog).findByText('没有这个用户名的账号')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'erin');
    await user.click(within(dialog).getByRole('button', { name: '发送邀请' }));

    const box = await screen.findByRole('region', { name: '等待接受的邀请' });
    expect(await within(box).findByText('erin')).toBeTruthy();
    // Invited is not joined.
    expect(screen.queryByRole('link', { name: /erin/ })).toBeNull();
    await user.click(within(box).getByRole('button', { name: '撤回对 erin 的邀请' }));
    await waitFor(() => expect(within(box).queryByText('erin')).toBeNull());
    expect(within(box).getByText('heidi')).toBeTruthy();
  });

  it('bars an account of several organizations from this one alone', async () => {
    serveMember('dave', () => member('dave', { shared: true }));
    const { user } = renderMembers(`${USERS}/dave`);
    await user.click(await screen.findByRole('button', { name: '停用用户' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('alertdialog');
    expect(within(dialog).getByText(/在其他组织中不受影响/)).toBeTruthy();
  });

  it('leaves the email and login method of such an account to its owner', async () => {
    serveMember('dave', () => member('dave', { shared: true }));
    serveMe(account('alice', { is_instance_admin: false }), [{ slug: ORG, name: 'Acme' }]);
    renderMembers(`${USERS}/dave`);
    expect(await screen.findByText(/该账号还属于其他组织/, {}, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('button', { name: '修改邮箱' })).toBeNull();
    expect(screen.queryByRole('button', { name: '更换登录方式' })).toBeNull();
  });
});
