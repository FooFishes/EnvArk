import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { account } from '@/test/session';
import { server } from '@/test/setup';

describe('overview', () => {
  it('shows every organization with what waits there and its projects', async () => {
    const { user, router } = renderApp('/');
    const acme = await screen.findByRole('region', { name: 'Acme' });
    expect(await within(acme).findByText(/^等待处理（\d+）$/)).toBeTruthy();
    expect(await within(acme).findByRole('link', { name: /^支付网关/ })).toBeTruthy();

    const harbor = screen.getByRole('region', { name: 'Harbor Labs' });
    expect(await within(harbor).findByText('没有需要处理的通知')).toBeTruthy();
    expect(await within(harbor).findByText('项目（2）')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'North Pier' })).toBeNull();

    await user.click(within(acme).getByRole('link', { name: 'Acme' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/projects`));
  });

  it('shows only what waits in full once there are more than two organizations', async () => {
    const { user } = renderApp('/');
    const waiting = await screen.findByText(/^等待处理（\d+）$/);
    await screen.findByText('没有需要处理的通知');
    await user.click(await screen.findByRole('button', { name: '加入 North Pier' }));
    await screen.findByRole('region', { name: 'North Pier' });
    expect(await screen.findByRole('link', { name: 'Harbor Labs 2 个项目' })).toBeTruthy();
    expect(screen.queryByText('没有需要处理的通知')).toBeNull();
    // The one in full stayed as it was while the new one was loading.
    expect(waiting.isConnected).toBe(true);
  });

  it('moves the organizations where something waits to the top', async () => {
    server.use(
      http.get('/api/v1/me', () =>
        HttpResponse.json({
          user: account('alice'),
          orgs: [
            { slug: 'h4rb0rx2', name: 'Harbor Labs' },
            { slug: 'unknown1', name: 'Quiet' },
            { slug: ORG, name: 'Acme' },
          ],
        }),
      ),
      http.get('/api/v1/orgs/unknown1', () =>
        HttpResponse.json({ slug: 'unknown1', name: 'Quiet', permissions: {} }),
      ),
      http.get('/api/v1/orgs/unknown1/*', () => new HttpResponse(null, { status: 403 })),
    );
    renderApp('/');
    await screen.findByRole('region', { name: 'Quiet' });
    await waitFor(() =>
      expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
        'Acme',
        'Harbor Labs',
        'Quiet',
      ]),
    );
  });

  it('puts the projects opened last first', async () => {
    localStorage.setItem(`envark.recentProjects.${ORG}`, JSON.stringify(['shared']));
    renderApp('/');
    const acme = await screen.findByRole('region', { name: 'Acme' });
    const first = (await within(acme).findByText('shared')).closest('ul')?.querySelector('a');
    expect(first?.textContent).toContain('共享凭据');
    localStorage.removeItem(`envark.recentProjects.${ORG}`);
  });

  it('creates an organization and opens it', async () => {
    const { user, router } = renderApp('/');
    await user.click(await screen.findByRole('button', { name: '新建组织' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('组织名称不能为空')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('组织名称'), 'Side Project');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/o\/\w+\/projects$/));
    expect(await screen.findByRole('button', { name: /^Side Project，切换组织/ })).toBeTruthy();
    expect(await screen.findByText('暂无项目')).toBeTruthy();
  });

  it('offers no new organization to users who are not instance administrators', async () => {
    renderApp('/', 'bob');
    await screen.findByRole('region', { name: 'Acme' });
    expect(screen.queryByRole('button', { name: '新建组织' })).toBeNull();
  });

  it('says so when the user belongs to no organization', async () => {
    server.use(
      http.get('/api/v1/me', () =>
        HttpResponse.json({
          user: {
            id: '1',
            username: 'bob',
            display_name: '',
            email: null,
            is_instance_admin: false,
            totp_enabled: false,
            passkey_enabled: false,
            has_password: true,
            language: 'zh-CN',
          },
          orgs: [],
        }),
      ),
    );
    renderApp('/', 'bob');
    expect(await screen.findByText('暂无组织')).toBeTruthy();
    expect(screen.getByText('收到组织的邀请邮件后，打开其中的链接即可加入')).toBeTruthy();
    expect(screen.getByRole('button', { name: '用户菜单' })).toBeTruthy();
  });
});

describe('invitations', () => {
  it('joins an organization once the user accepts', async () => {
    const { user } = renderApp('/');
    const box = await screen.findByRole('region', { name: '组织邀请' });
    expect(within(box).getByText('erin 邀请你加入 North Pier')).toBeTruthy();
    expect(within(box).getByText('审计员')).toBeTruthy();
    expect(within(box).getByText('6 天后失效')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'North Pier' })).toBeNull();

    await user.click(within(box).getByRole('button', { name: '加入 North Pier' }));
    expect(await screen.findByRole('region', { name: 'North Pier' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('region', { name: '组织邀请' })).toBeNull());
    expect(screen.getByRole('region', { name: 'North Pier' })).toBeTruthy();
  });

  it('declines without joining, after asking', async () => {
    const { user } = renderApp('/');
    await user.click(await screen.findByRole('button', { name: '拒绝 North Pier 的邀请' }));
    const confirm = await screen.findByRole('alertdialog', { name: '拒绝 North Pier 的邀请？' });
    expect(screen.getByText('erin 邀请你加入 North Pier')).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: '拒绝' }));
    await waitFor(() => expect(screen.queryByRole('region', { name: '组织邀请' })).toBeNull());
    expect(screen.queryByRole('region', { name: 'North Pier' })).toBeNull();
  });

  it('says so when the invitation is gone', async () => {
    server.use(
      http.post('/api/v1/me/invitations/:id/accept', () =>
        HttpResponse.json(
          { status: 404, code: 'not_found', title: 'not_found', errors: [] },
          { status: 404, headers: { 'Content-Type': 'application/problem+json' } },
        ),
      ),
    );
    const { user } = renderApp('/');
    await user.click(await screen.findByRole('button', { name: '加入 North Pier' }));
    expect((await screen.findByRole('alert')).textContent).toBe('North Pier 的邀请已撤回或失效');
  });

  it('shows on the switcher inside an organization', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: 'Acme，切换组织，1 个组织邀请' }));
    expect(await screen.findByRole('menuitem', { name: /个人总览.*1 个组织邀请/ })).toBeTruthy();
  });
});
