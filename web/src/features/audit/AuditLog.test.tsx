import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { actionLabel, detailRows } from './labels';
import { rangeSummary, resolveRange } from './range';

const bodyRows = (table: HTMLElement) => within(table).getAllByRole('row').slice(1);

describe('audit log', () => {
  it('filters by action type', async () => {
    const { user, router } = renderApp(`/o/${ORG}/audit`);
    const table = await screen.findByRole('table');
    await waitFor(() => expect(within(table).getAllByText('读取密钥').length).toBeGreaterThan(0));
    expect(within(table).getByText('登录失败')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: /^操作类型/ }));
    await user.click(await screen.findByRole('menuitem', { name: '登录失败' }));

    await waitFor(() => expect(bodyRows(table)).toHaveLength(1));
    const [row] = bodyRows(table);
    if (!row) throw new Error('no row');
    expect(within(row).getAllByText('dave')).toHaveLength(2);
    expect(within(row).getByText('失败')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ action: 'auth.login_failed' });
    expect(screen.getByRole('button', { name: '操作类型：登录失败' })).toBeTruthy();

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

  it('summarizes the default range as days', () => {
    const now = new Date(2026, 11, 11, 14, 30);
    const r = resolveRange('7d', undefined, undefined, now);
    expect(rangeSummary(r.firstDay, r.lastDay, now)).toBe('12 月 4 日至 12 月 11 日');
    const custom = resolveRange('custom', '2026-12-01', '2026-12-03', now);
    expect(new Date(custom.to ?? '').getDate()).toBe(4);
  });
});
