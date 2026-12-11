import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { server } from '@/test/setup';

const bodyRows = (table: HTMLElement) => within(table).getAllByRole('row').slice(1);

beforeEach(() => {
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:audit');
  vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
  // Following the download link would move the test document to the blob address.
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
});
afterEach(() => vi.restoreAllMocks());

describe('实例审计', () => {
  it('lists instance-level operations and none of the organization', async () => {
    const { user, router } = renderApp(`/o/${ORG}/instance/mail`);
    const tabs = await screen.findByRole('navigation', { name: '实例设置' });
    await user.click(within(tabs).getByRole('link', { name: '实例审计' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/instance/audit`));
    const frame = await screen.findByRole('region', { name: '实例审计' });
    const current = within(frame).getByRole('link', { name: '实例审计' });
    expect(current.getAttribute('aria-current')).toBe('page');
    const table = within(frame).getByRole('table');
    await waitFor(() => expect(within(table).getByText('修改邮件发信设置')).toBeTruthy());
    expect(within(table).getByText('生成快照')).toBeTruthy();
    // Logins of members go to their organizations' logs.
    expect(within(table).queryByText('登录失败')).toBeNull();
    // Scheduled snapshots have no user behind them.
    expect(within(table).getByText('系统')).toBeTruthy();
    expect(within(table).queryByText('读取密钥')).toBeNull();
    expect(within(table).queryByText('新建项目')).toBeNull();
  });

  it('filters by the instance action types and opens a row', async () => {
    const { user, router } = renderApp(`/o/${ORG}/instance/audit`);
    const table = await screen.findByRole('table');
    await waitFor(() => expect(within(table).getByText('生成快照')).toBeTruthy());

    await user.click(screen.getByRole('button', { name: /^操作类型/ }));
    expect(await screen.findByRole('menuitem', { name: '新增身份提供方' })).toBeTruthy();
    expect(screen.queryByRole('menuitem', { name: '读取密钥' })).toBeNull();
    await user.click(screen.getByRole('menuitem', { name: '修改邮件发信设置' }));

    await waitFor(() => expect(bodyRows(table)).toHaveLength(1));
    const [row] = bodyRows(table);
    if (!row) throw new Error('no row');
    expect(within(row).getByText('alice')).toBeTruthy();
    expect(within(row).getByText('成功')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ action: 'mail.update' });

    await user.click(screen.getByRole('button', { name: /^操作类型/ }));
    await user.click(await screen.findByRole('menuitem', { name: '生成快照' }));
    await waitFor(() => expect(bodyRows(table)).toHaveLength(1));
    const [snapshot] = bodyRows(table);
    if (!snapshot) throw new Error('no row');
    await user.click(within(snapshot).getByRole('button', { name: '展开详情' }));
    expect(await within(table).findByText('触发方式')).toBeTruthy();
    expect(within(table).getByText('定时快照')).toBeTruthy();
    expect(within(table).getByText('推送成功')).toBeTruthy();
  });

  it('exports the events matching the filter', async () => {
    let asked: URL | undefined;
    server.use(
      http.get('/api/v1/instance/audit/export', ({ request }) => {
        asked = new URL(request.url);
        return new HttpResponse('time,actor', {
          headers: {
            'Content-Type': 'text/csv; charset=utf-8',
            'Content-Disposition': 'attachment; filename="envark-instance-audit-20261211-120000.csv"',
          },
        });
      }),
    );
    const { user } = renderApp(`/o/${ORG}/instance/audit?action=mail.update&actor=ali`);
    await screen.findByRole('table');
    await user.click(screen.getByRole('button', { name: '导出' }));
    await waitFor(() => expect(URL.createObjectURL).toHaveBeenCalledTimes(1));
    expect(asked?.searchParams.get('action')).toBe('mail.update');
    expect(asked?.searchParams.get('actor')).toBe('ali');
  });

  it('is hidden from users outside the instance group', async () => {
    renderApp(`/o/${ORG}/instance/audit`, 'carol');
    expect(await screen.findByText('无权访问')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });
});
