import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ApiError } from '@/api/client';
import { queryClient } from '@/api/query';
import { server } from '@/test/setup';
import { ORG, renderApp } from './testing';

describe('shell', () => {
  it('opens the user menu with name, email, settings, language and logout', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: '用户菜单' }));
    const menu = await screen.findByRole('menu');
    expect(within(menu).getByText('Alice Chen')).toBeTruthy();
    expect(within(menu).getByText('alice@acme.example')).toBeTruthy();
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((i) => i.textContent),
    ).toEqual(['个人设置', '语言简体中文', '退出登录']);
    await user.click(within(menu).getByRole('menuitem', { name: '个人设置' }));
    expect(router.state.location.pathname).toBe(`/o/${ORG}/profile`);
  });

  it('offers the languages from the user menu', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: '用户菜单' }));
    await user.click(await screen.findByRole('menuitem', { name: /^语言/ }));
    const options = await screen.findAllByRole('menuitemradio');
    expect(options.map((o) => [o.textContent, o.getAttribute('aria-checked')])).toEqual([
      ['简体中文', 'true'],
      ['English', 'false'],
    ]);
  });

  it('logs out to the login page without a way back into the console', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await screen.findByText('payment-api');
    await user.click(await screen.findByRole('button', { name: '用户菜单' }));
    await user.click(await screen.findByRole('menuitem', { name: '退出登录' }));
    expect(await screen.findByRole('button', { name: '登录' })).toBeTruthy();
    await new Promise((r) => setTimeout(r, 300));
    expect(router.state.location.pathname).toBe('/login');
    expect(router.state.location.search).toEqual({});
  });

  it('lists organizations with the current one marked', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('button', { name: /切换组织$/ }));
    const item = await screen.findByRole('menuitem');
    expect(item.getAttribute('aria-current')).toBe('true');
  });

  it('opens the first menu the user sees when switching organization', async () => {
    const { db } = await import('@/mocks/handlers');
    db.memberAccess = {};
    const { user, router } = renderApp(`/o/${ORG}/profile`, 'bob');
    await user.click(await screen.findByRole('button', { name: /切换组织$/ }));
    await user.click(await screen.findByRole('menuitem'));
    await waitFor(() => expect(router.state.location.pathname).not.toBe(`/o/${ORG}/profile`));
    // bob sees no project, so 密钥 is not the first menu.
    expect(router.state.location.pathname).not.toBe(`/o/${ORG}/projects`);
    expect(screen.queryByText('无权访问')).toBeNull();
  });

  it('returns to the same page, search included, after the session expires', async () => {
    const { router } = renderApp(`/o/${ORG}/projects?q=pay`);
    await screen.findByRole('table');
    // Any request that finds the session ended sends the user to login.
    localStorage.removeItem('envark.mock.session');
    await queryClient
      .fetchQuery({
        queryKey: ['expired'],
        queryFn: () => Promise.reject(new ApiError(401, 'unauthenticated', '')),
        retry: false,
      })
      .catch(() => {});
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toEqual({ redirect: `/o/${ORG}/projects?q=pay` });
  });

  it('shows a missing page inside the shell', async () => {
    renderApp(`/o/${ORG}/projects/legacy-api`);
    expect(await screen.findByText('资源不存在')).toBeTruthy();
    expect(screen.getByText('项目 legacy-api 不存在或已被删除')).toBeTruthy();
    expect(screen.getByRole('navigation', { name: '菜单' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '返回项目列表' })).toBeTruthy();
  });

  it('shows an unknown path inside an organization in the shell', async () => {
    renderApp(`/o/${ORG}/nowhere`);
    expect(await screen.findByText('资源不存在')).toBeTruthy();
    expect(screen.getAllByRole('navigation', { name: '菜单' })).toHaveLength(1);
  });

  it('shows an unknown path outside organizations on its own', async () => {
    renderApp('/nowhere/at/all');
    expect(await screen.findByText('资源不存在')).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: '菜单' })).toBeNull();
  });

  it('names a lost connection under the top bar until a request succeeds again', async () => {
    server.use(http.get('/api/v1/orgs/:org/projects', () => HttpResponse.error()));
    const { user } = renderApp(`/o/${ORG}/projects`);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '无法连接服务端');
    expect(screen.getByText('页面未能加载')).toBeTruthy();
    expect(screen.getByRole('navigation', { name: '菜单' })).toBeTruthy();

    server.resetHandlers();
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByRole('table')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('unfolds the menu from the top bar and folds it on Escape or a new page', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    const toggle = await screen.findByRole('button', { name: '菜单' });
    const nav = screen.getByRole('navigation', { name: '菜单' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');

    await user.click(toggle);
    expect(nav.hasAttribute('data-open')).toBe(true);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement?.closest('nav')).toBe(nav);

    await user.keyboard('{Escape}');
    expect(nav.hasAttribute('data-open')).toBe(false);
    expect(document.activeElement).toBe(toggle);

    await user.click(toggle);
    await user.click(within(nav).getByRole('link', { name: '审计日志' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/audit`));
    expect(screen.getByRole('navigation', { name: '菜单' }).hasAttribute('data-open')).toBe(false);
  });

  it('leaves an error page when another menu is opened', async () => {
    const { user } = renderApp(`/o/${ORG}/projects/legacy-api`);
    expect(await screen.findByText('资源不存在')).toBeTruthy();
    await user.click(screen.getByRole('link', { name: '密钥' }));
    expect(await screen.findByRole('table')).toBeTruthy();
    expect(screen.queryByText('资源不存在')).toBeNull();
  });
});
