import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { EventView, ListOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { server } from '@/test/setup';
import { actionLabel, detailRows } from './labels';
import { rangeSummary, resolveRange } from './range';

const bodyRows = (table: HTMLElement) => within(table).getAllByRole('row').slice(1);

describe('audit log', () => {
  it('filters by action type', async () => {
    const { user, router } = renderApp(`/o/${ORG}/audit`);
    const table = await screen.findByRole('table');
    await waitFor(() => expect(within(table).getAllByText('读取密钥').length).toBeGreaterThan(0));
    // Members' logins are listed here; instance-level operations in 实例审计.
    expect(within(table).getAllByText('登录失败').length).toBeGreaterThan(0);
    expect(within(table).queryByText('修改邮件发信设置')).toBeNull();

    await user.click(screen.getByRole('button', { name: /^操作类型/ }));
    expect(screen.queryByRole('menuitem', { name: '生成快照' })).toBeNull();
    await user.click(await screen.findByRole('menuitem', { name: '回滚环境' }));

    await waitFor(() => expect(bodyRows(table)).toHaveLength(1));
    const [row] = bodyRows(table);
    if (!row) throw new Error('no row');
    expect(within(row).getByText('bob')).toBeTruthy();
    expect(within(row).getByText('payment-api/staging')).toBeTruthy();
    expect(within(row).getByText('成功')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ action: 'environment.rollback' });
    expect(screen.getByRole('button', { name: '操作类型：回滚环境' })).toBeTruthy();

    // A row opens to show its details.
    await user.click(within(row).getByRole('button', { name: '展开详情' }));
    expect(await within(table).findByText('来源 IP')).toBeTruthy();
    expect(within(table).getByText('10.0.3.21')).toBeTruthy();
  });

  it('shows the detail of a read as labelled rows', async () => {
    const { user } = renderApp(`/o/${ORG}/audit?action=secret.read`);
    const table = await screen.findByRole('table');
    await waitFor(() => expect(bodyRows(table).length).toBeGreaterThan(0));
    const [row] = bodyRows(table);
    if (!row) throw new Error('no row');
    await user.click(row);
    expect(await within(table).findByText('用途')).toBeTruthy();
    expect(within(table).getByText('显示')).toBeTruthy();
    expect(within(table).getByText('v1')).toBeTruthy();
  });

  it('keeps the page in the address, so a refresh stays on it', async () => {
    const event = (key: string): EventView => ({
      id: key,
      at: '2026-12-01T00:00:00Z',
      actor_type: 'user',
      actor: 'alice',
      action: 'secret.read',
      resource_type: 'secret',
      resource: `payment-api/dev/${key}`,
      result: 'success',
      ip: '127.0.0.1',
      detail: {},
    });
    server.use(
      http.get('/api/v1/orgs/:org/audit', ({ request }) => {
        const query = new URL(request.url).searchParams;
        const cursor = query.get('cursor');
        const list = query.get('action') ? 'READ' : 'ALL';
        return HttpResponse.json<ListOutputBody>({
          events: [event(cursor === 'c2' ? `${list}_PAGE_2` : `${list}_PAGE_1`)],
          next_cursor: cursor ? null : 'c2',
          actions: ['secret.read', 'secret.update'],
        });
      }),
    );
    const { user, router, unmount } = renderApp(`/o/${ORG}/audit`);
    expect(await screen.findByText('payment-api/dev/ALL_PAGE_1')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '下一页' }));
    expect(await screen.findByText('payment-api/dev/ALL_PAGE_2')).toBeTruthy();
    expect(screen.getByText('第 2 页')).toBeTruthy();
    expect(router.state.location.search).toEqual({ pages: ['c2'] });
    const href = router.state.location.href;

    // A refresh opens the same address and the same page.
    unmount();
    const again = renderApp(href);
    expect(await screen.findByText('payment-api/dev/ALL_PAGE_2')).toBeTruthy();
    expect(screen.getByText('第 2 页')).toBeTruthy();
    // Another filter starts again from the first page.
    await again.user.click(screen.getByRole('button', { name: /^操作类型/ }));
    await again.user.click(await screen.findByRole('menuitem', { name: '读取密钥' }));
    expect(await screen.findByText('payment-api/dev/READ_PAGE_1')).toBeTruthy();
    expect(again.router.state.location.search).toEqual({ action: 'secret.read' });
  });

  it('is denied to members without the audit permission', async () => {
    renderApp(`/o/${ORG}/audit`, 'bob');
    expect(await screen.findByText('无权访问')).toBeTruthy();
    expect(screen.getByText('当前身份没有「审计日志」的查看权限')).toBeTruthy();
    // The page stays inside the shell.
    expect(screen.getByRole('navigation', { name: '菜单' })).toBeTruthy();
  });
});

describe('audit labels', () => {
  it('names actions and keeps unknown codes', () => {
    expect(actionLabel('secret.read')).toBe('读取密钥');
    expect(actionLabel('environment.rollback')).toBe('回滚环境');
    expect(actionLabel('future.thing')).toBe('future.thing');
  });

  it('turns detail fields into rows', () => {
    expect(detailRows({ purpose: 'copy', version: 3, settings: ['file_size_limit'] })).toEqual([
      { label: '用途', value: '复制' },
      { label: '版本', value: 'v3', mono: true },
      { label: '设置项', value: '单个文件的大小上限' },
    ]);
    expect(detailRows(null)).toEqual([]);
  });

  it('names the fields of snapshots, storage targets and restores', () => {
    expect(
      detailRows(
        { origin: 'manual', pushed: ['local'], failed: [], pruned: { local: 2 }, prune_failed: ['dav'] },
        'backup.snapshot',
      ),
    ).toEqual([
      { label: '触发方式', value: '立即备份' },
      { label: '推送成功', value: 'local' },
      { label: '推送失败', value: '—' },
      { label: '清理旧快照', value: 'local 2 份' },
      { label: '旧快照未清理', value: 'dav' },
    ]);
    // kind is the storage type of a target, the authentication of a machine identity.
    expect(detailRows({ kind: 'webdav', secret_changed: false }, 'backup.target_update')).toEqual([
      { label: '存储类型', value: 'WebDAV' },
      { label: '更换密钥', value: '否' },
    ]);
    expect(detailRows({ kind: 'approle' }, 'machine.create')).toEqual([
      { label: '认证方式', value: 'AppRole' },
    ]);
    expect(detailRows({ rows: 120, source_version: 'v1.2.0' }, 'instance.restore')).toEqual([
      { label: '恢复的行数', value: '120 行' },
      { label: '快照来源版本', value: 'v1.2.0', mono: true },
    ]);
  });

  it('labels email changes and failed re-verifications', () => {
    expect(actionLabel('member.email_change')).toBe('修改邮箱');
    expect(detailRows({ from_email: '', to_email: 'bob@example.com' })).toEqual([
      { label: '原邮箱', value: '—', mono: true },
      { label: '新邮箱', value: 'bob@example.com', mono: true },
    ]);
    expect(detailRows({ reauth: true, locked: true })).toEqual([
      { label: '发生于', value: '重新验证身份' },
      { label: '失败次数达到上限', value: '是，当前登录已退出' },
    ]);
  });

  it('summarizes the default range as days', () => {
    const now = new Date(2026, 11, 11, 14, 30);
    const r = resolveRange('7d', undefined, undefined, now);
    expect(rangeSummary(r.firstDay, r.lastDay, now)).toBe('12 月 4 日至 12 月 11 日');
    const custom = resolveRange('custom', '2026-12-01', '2026-12-03', now);
    expect(new Date(custom.to ?? '').getDate()).toBe(4);
  });
});
