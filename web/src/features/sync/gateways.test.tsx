import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const PAGE = `/o/${ORG}/sync/gateways`;

const rowOf = async (name: string) => {
  const list = await screen.findByRole('region', { name: '内网网关' });
  const row = (await within(list).findByRole('rowheader', { name })).closest('tr');
  if (!row) throw new Error(`no row ${name}`);
  return row;
};

describe('内网网关', () => {
  it('lists gateways with their state, last connection and where they run', async () => {
    renderApp(PAGE);
    const office = await rowOf('office');
    expect(within(office).getByText('在线')).toBeTruthy();
    expect(within(office).getByText('3 小时前')).toBeTruthy();
    expect(within(office).getByText(/gw-01\.office\.internal/)).toBeTruthy();
    expect(within(office).getByText('1 个')).toBeTruthy();
    const backup = await rowOf('idc-backup');
    expect(within(backup).getByText('离线')).toBeTruthy();
    expect(within(backup).getByText('5 天前')).toBeTruthy();
  });

  it('refuses deleting a gateway in use, and deletes an unused one', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '删除 office' }));
    const inUse = await screen.findByRole('alertdialog', { name: '删除内网网关 office？' });
    await user.click(within(inUse).getByRole('button', { name: '删除' }));
    expect(await within(inUse).findByText('还有数据库连接经由这个网关，先修改这些连接')).toBeTruthy();
    await user.click(within(inUse).getByRole('button', { name: '取消' }));

    await user.click(screen.getByRole('button', { name: '删除 idc-backup' }));
    const unused = await screen.findByRole('alertdialog', { name: '删除内网网关 idc-backup？' });
    await user.click(within(unused).getByRole('button', { name: '删除' }));
    expect(await screen.findByText('已删除内网网关 idc-backup')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('rowheader', { name: 'idc-backup' })).toBeNull());
  });

  it('adds a gateway with a one-time command', async () => {
    const { user } = renderApp(PAGE);
    await rowOf('office');
    await user.click(screen.getByRole('button', { name: '添加内网网关' }));
    const add = await screen.findByRole('dialog', { name: '添加内网网关' });
    const name = within(add).getByLabelText('名称');
    await user.type(name, 'Lab');
    await user.click(within(add).getByRole('button', { name: '生成注册命令' }));
    expect(within(add).getByText('仅限小写字母、数字与连字符（-），以字母或数字开头')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'office');
    await user.click(within(add).getByRole('button', { name: '生成注册命令' }));
    expect(await within(add).findByText('名称已被占用')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'lab');
    await user.click(within(add).getByRole('button', { name: '生成注册命令' }));

    const shown = await screen.findByRole('dialog', { name: '在内网服务器上运行' });
    expect(
      within(shown).getByText(/envarkd --gateway --server http:\/\/localhost(:\d+)? --token/),
    ).toBeTruthy();
    expect(within(shown).getByRole('img', { name: '已隐藏' })).toBeTruthy();
    await user.click(within(shown).getByRole('button', { name: '显示令牌' }));
    expect(within(shown).getByText(/egw_[\w-]{43}/)).toBeTruthy();
    expect(within(shown).getByText(/令牌只能使用一次/)).toBeTruthy();
    await user.click(within(shown).getByRole('button', { name: '完成' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '在内网服务器上运行' })).toBeNull());
  });

  it('registers a gateway again after a confirmation', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '重新注册 office' }));
    const confirm = await screen.findByRole('alertdialog', { name: '重新注册内网网关 office？' });
    expect(within(confirm).getByText(/原来的网关断开连接/)).toBeTruthy();
    await user.click(within(confirm).getByRole('button', { name: '生成注册命令' }));
    const shown = await screen.findByRole('dialog', { name: '在内网服务器上运行' });
    expect(within(shown).getByText('office')).toBeTruthy();
  });

  it('is read-only for an auditor', async () => {
    renderApp(PAGE, 'carol');
    await rowOf('office');
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '删除 office' })).toBeNull();
    expect(screen.queryByRole('button', { name: '重新注册 office' })).toBeNull();
    expect(screen.queryByRole('button', { name: '添加内网网关' })).toBeNull();
  });

  it('shows the gateway of a connection and reports an offline gateway', async () => {
    const { user } = renderApp(`/o/${ORG}/sync/databases`);
    const list = await screen.findByRole('region', { name: '数据库' });
    const warehouse = (await within(list).findByRole('rowheader', { name: 'warehouse' })).closest('tr');
    if (!warehouse) throw new Error('no row');
    expect(within(warehouse).getByText('经由 office')).toBeTruthy();

    await user.click(within(list).getByRole('button', { name: '修改 payment-db' }));
    const dialog = await screen.findByRole('dialog', { name: '修改数据库连接' });
    await waitFor(() =>
      expect(within(dialog).getByRole('option', { name: '经由 idc-backup（离线）' })).toBeTruthy(),
    );
    await user.selectOptions(within(dialog).getByLabelText('网络'), 'idc-backup');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('内网网关 idc-backup 不在线')).toBeTruthy();
    await user.selectOptions(within(dialog).getByLabelText('网络'), 'office');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('连接成功')).toBeTruthy();
  });
});
