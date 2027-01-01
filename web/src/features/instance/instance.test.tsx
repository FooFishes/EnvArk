import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MetaOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { server } from '@/test/setup';

function deliver(...capabilities: string[]) {
  server.use(
    http.get('/api/v1/meta', () =>
      HttpResponse.json<MetaOutputBody>({
        version: 'dev (mock)',
        api_version: 1,
        initialized: true,
        sealed: false,
        registration: false,
        mcp: false,
        capabilities: ['secrets', 'audit', ...capabilities],
      }),
    ),
  );
}

describe('实例设置', () => {
  it('lists only delivered pages and opens the first one', async () => {
    deliver('backup');
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('link', { name: '实例设置' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/instance/backup`));
    const tabs = await screen.findByRole('navigation', { name: '实例设置' });
    expect([...tabs.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['备份与恢复']);
  });

  it('hides the menu and the pages while none is delivered', async () => {
    deliver();
    const { router } = renderApp(`/o/${ORG}/instance/idp`);
    expect(await screen.findByRole('navigation', { name: '菜单' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: '实例设置' })).toBeNull();
    expect(router.state.location.pathname).toBe(`/o/${ORG}/instance/idp`);
    expect(await screen.findByText('资源不存在')).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: '实例设置' })).toBeNull();
  });

  it('forbids a delivered page to a user without the instance group', async () => {
    deliver('backup');
    renderApp(`/o/${ORG}/instance/backup`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
  });
});
