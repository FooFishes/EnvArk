import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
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
    expect(screen.getByText('2 个组织')).toBeTruthy();

    await user.click(within(acme).getByRole('link', { name: 'Acme' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/projects`));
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
    expect(await screen.findByRole('button', { name: 'Side Project，切换组织' })).toBeTruthy();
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
    expect(screen.getByText('组织管理员把你加入组织后，组织会显示在这里')).toBeTruthy();
    expect(screen.getByRole('button', { name: '用户菜单' })).toBeTruthy();
  });
});
