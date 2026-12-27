import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const DATABASES = `/o/${ORG}/sync/databases`;
const ROTATIONS = `/o/${ORG}/sync/rotations`;
const CREDENTIALS = `/o/${ORG}/sync/credentials`;

const rowOf = async (region: string, name: string) => {
  const list = await screen.findByRole('region', { name: region });
  const row = (await within(list).findByRole('rowheader', { name })).closest('tr');
  if (!row) throw new Error(`no row ${name}`);
  return row;
};

describe('数据库', () => {
  it('lists the connections with their address and what uses them', async () => {
    renderApp(DATABASES);
    const db = await rowOf('数据库', 'payment-db');
    expect(within(db).getByText('PostgreSQL')).toBeTruthy();
    expect(within(db).getByText('db-prod.internal:5432/payment')).toBeTruthy();
    expect(within(db).getByText('payment_readonly')).toBeTruthy();
    expect(within(db).getByText('临时账号 1 个')).toBeTruthy();
    const warehouse = await rowOf('数据库', 'warehouse');
    expect(within(warehouse).getByText('自动轮换 1 条')).toBeTruthy();
    expect(within(warehouse).getByText('—')).toBeTruthy();
  });

  it('shows every tab of 同步与轮换', async () => {
    renderApp(DATABASES);
    const tabs = await screen.findByRole('navigation', { name: '同步与轮换' });
    for (const name of ['同步目标', '数据库', '自动轮换', '动态凭据'])
      expect(within(tabs).getByRole('link', { name })).toBeTruthy();
    const current = () => within(tabs).getAllByRole('link', { current: 'page' });
    expect(current().map((a) => a.textContent)).toEqual(['数据库']);
  });

  it('adds a connection after testing it', async () => {
    const { user } = renderApp(DATABASES);
    await screen.findByRole('rowheader', { name: 'payment-db' });
    await user.click(screen.getByRole('button', { name: '添加数据库连接' }));
    const dialog = await screen.findByRole('dialog', { name: '添加数据库连接' });
    await user.click(within(dialog).getByRole('radio', { name: 'Redis' }));
    await user.selectOptions(within(dialog).getByLabelText('项目'), 'web-app');
    await user.type(within(dialog).getByLabelText('名称'), 'sessions');
    await user.type(within(dialog).getByLabelText('主机'), 'denied.internal');
    await user.type(within(dialog).getByLabelText('密码'), 'admin-pw');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('管理账号的密码错误或权限不足')).toBeTruthy();

    const host = within(dialog).getByLabelText('主机');
    await user.clear(host);
    await user.type(host, 'redis.internal');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('连接成功')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('临时账号的 ACL 规则'), '~session:* +@read');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加数据库连接 sessions')).toBeTruthy();
    const row = await rowOf('数据库', 'sessions');
    expect(within(row).getByText('redis.internal:6379')).toBeTruthy();
    expect(within(row).getByText('~session:* +@read')).toBeTruthy();
  });

  it('keeps the saved password when changing a connection', async () => {
    const { user } = renderApp(DATABASES);
    await user.click(await screen.findByRole('button', { name: '修改 payment-cache' }));
    const dialog = await screen.findByRole('dialog', { name: '修改数据库连接' });
    expect(within(dialog).getByText('留空则保留已保存的密码')).toBeTruthy();
    expect(within(dialog).queryByRole('radio', { name: 'Redis' })).toBeNull();
    const host = within(dialog).getByLabelText('主机');
    await user.clear(host);
    await user.type(host, 'cache-v2.internal');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存数据库连接 payment-cache')).toBeTruthy();
    expect(await screen.findByText('cache-v2.internal:6379')).toBeTruthy();
  });

  it('refuses deleting a connection still in use', async () => {
    const { user } = renderApp(DATABASES);
    await user.click(await screen.findByRole('button', { name: '删除 payment-db' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除数据库连接 payment-db？' });
    await user.click(within(dialog).getByRole('button', { name: '删除' }));
    expect(await within(dialog).findByText('还有自动轮换或未到期的临时账号')).toBeTruthy();
  });

  it('requests a temporary account from a row and shows the password once', async () => {
    const { user } = renderApp(DATABASES);
    await user.click(await screen.findByRole('button', { name: '申请 payment-db 的临时账号' }));
    const dialog = await screen.findByRole('dialog', { name: '临时账号已创建' });
    expect(within(dialog).getByText('关闭后无法再次查看密码')).toBeTruthy();
    expect(within(dialog).getByText('db-prod.internal:5432')).toBeTruthy();
    expect(within(dialog).getByText(/^envark_[a-z0-9]{12}$/)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '显示密码' }));
    expect(within(dialog).getByText(/^[A-Za-z0-9]{32}$/)).toBeTruthy();
  });

  it('is read-only for an auditor', async () => {
    renderApp(DATABASES, 'carol');
    await rowOf('数据库', 'payment-db');
    expect(screen.queryByRole('button', { name: '添加数据库连接' })).toBeNull();
    expect(screen.queryByRole('button', { name: '修改 payment-db' })).toBeNull();
    expect(screen.queryByRole('button', { name: '申请 payment-db 的临时账号' })).toBeNull();
  });
});

describe('自动轮换', () => {
  it('lists rotations with their next run and last result', async () => {
    renderApp(ROTATIONS);
    const row = await rowOf('自动轮换', 'prod /warehouse/WAREHOUSE_PASSWORD');
    expect(within(row).getByText('warehouse')).toBeTruthy();
    expect(within(row).getByText('etl')).toBeTruthy();
    expect(within(row).getByText('30 天')).toBeTruthy();
    expect(within(row).getByText('成功')).toBeTruthy();
  });

  it('turns rotation on for a key, which then cannot be edited by hand', async () => {
    const { user } = renderApp(ROTATIONS);
    await rowOf('自动轮换', 'prod /warehouse/WAREHOUSE_PASSWORD');
    await user.click(screen.getByRole('button', { name: '开启自动轮换' }));
    const dialog = await screen.findByRole('dialog', { name: '开启自动轮换' });
    await user.selectOptions(within(dialog).getByLabelText('数据库连接'), 'payment-api/payment-db');
    await user.type(within(dialog).getByLabelText('账号'), 'missing');
    await waitFor(() => expect(within(dialog).getByRole('option', { name: 'staging' })).toBeTruthy());
    await user.selectOptions(within(dialog).getByLabelText('环境'), 'staging');
    await waitFor(() =>
      expect(within(dialog).getByRole('option', { name: '/db/DATABASE_URL' })).toBeTruthy(),
    );
    // Only single-line text keys of its own are offered.
    await user.selectOptions(within(dialog).getByLabelText('密钥'), '/db/DATABASE_URL');
    await user.click(within(dialog).getByRole('button', { name: '开启' }));
    expect(await within(dialog).findByText('账号不存在')).toBeTruthy();

    const account = within(dialog).getByLabelText('账号');
    await user.clear(account);
    await user.type(account, 'payment');
    await user.click(within(dialog).getByRole('button', { name: '开启' }));
    expect(await screen.findByText('已开启自动轮换 DATABASE_URL')).toBeTruthy();
    await rowOf('自动轮换', 'staging /db/DATABASE_URL');
  });

  it('marks a rotated key on the secrets page and does not offer editing it', async () => {
    renderApp(`/o/${ORG}/projects/data-pipeline/e/prod`);
    const key = await screen.findByRole('button', { name: '分享 WAREHOUSE_PASSWORD' });
    const row = key.closest('tr');
    if (!row) throw new Error('no row');
    expect(within(row).getByText('自动轮换')).toBeTruthy();
    expect(within(row).queryByRole('button', { name: '修改 WAREHOUSE_PASSWORD 的值' })).toBeNull();
  });

  it('changes the period and turns rotation off', async () => {
    const { user } = renderApp(ROTATIONS);
    await user.click(await screen.findByRole('button', { name: '修改 WAREHOUSE_PASSWORD 的周期' }));
    const period = await screen.findByRole('dialog', { name: '修改轮换周期' });
    const input = within(period).getByLabelText('轮换周期（天）');
    await user.clear(input);
    await user.type(input, '400');
    expect(within(period).getByText('1 至 365 天')).toBeTruthy();
    await user.clear(input);
    await user.type(input, '7');
    await user.click(within(period).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改 WAREHOUSE_PASSWORD 的轮换周期')).toBeTruthy();
    expect(await screen.findByText('7 天')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '关闭 WAREHOUSE_PASSWORD 的自动轮换' }));
    const confirm = await screen.findByRole('alertdialog', { name: '关闭 WAREHOUSE_PASSWORD 的自动轮换？' });
    await user.click(within(confirm).getByRole('button', { name: '关闭' }));
    expect(await screen.findByText('已关闭自动轮换 WAREHOUSE_PASSWORD')).toBeTruthy();
    expect(await screen.findByText('暂无自动轮换')).toBeTruthy();
  });
});

describe('动态凭据', () => {
  it('requests an account by choosing a connection, then revokes one early', async () => {
    const { user } = renderApp(CREDENTIALS);
    const seeded = await rowOf('动态凭据', 'envark_k3m9q2x7p4za');
    expect(within(seeded).getByText('alice')).toBeTruthy();
    expect(within(seeded).getByText(/分钟后/)).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '申请动态凭据' }));
    const dialog = await screen.findByRole('dialog', { name: '申请动态凭据' });
    // Only connections that hand out accounts are offered.
    expect(within(dialog).queryByRole('option', { name: /warehouse/ })).toBeNull();
    await user.selectOptions(within(dialog).getByLabelText('数据库连接'), 'payment-api/payment-cache');
    await user.click(within(dialog).getByRole('button', { name: '申请' }));
    const created = await screen.findByRole('dialog', { name: '临时账号已创建' });
    expect(within(created).getByText('cache-prod.internal:6379')).toBeTruthy();
    const [, close] = within(created).getAllByRole('button', { name: '关闭' });
    if (!close) throw new Error('no close button');
    await user.click(close);

    await user.click(screen.getByRole('button', { name: '提前收回 envark_k3m9q2x7p4za' }));
    const confirm = await screen.findByRole('alertdialog', { name: '提前收回 envark_k3m9q2x7p4za？' });
    await user.click(within(confirm).getByRole('button', { name: '收回' }));
    expect(await screen.findByText('已收回临时账号 envark_k3m9q2x7p4za')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('rowheader', { name: 'envark_k3m9q2x7p4za' })).toBeNull());
  });
});
