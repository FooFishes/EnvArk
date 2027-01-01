import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const PAGE = `/o/${ORG}/sync`;

const page = () => screen.findByRole('region', { name: '同步目标' });

describe('同步与轮换', () => {
  it('lists the targets with their platform, scope and last result', async () => {
    renderApp(PAGE);
    const list = await page();
    const row = (await within(list).findByRole('rowheader', { name: 'payment-github' })).closest('tr');
    if (!row) throw new Error('no row');
    expect(within(row).getByText('GitHub Actions')).toBeTruthy();
    expect(within(row).getByText('acme/payment-api (production)')).toBeTruthy();
    expect(within(row).getByText('payment-api / prod')).toBeTruthy();
    expect(within(row).getByText('成功')).toBeTruthy();
    expect(within(list).getByText('shared / prod / ai')).toBeTruthy();
  });

  it('searches the targets by name', async () => {
    const { user } = renderApp(PAGE);
    const region = await page();
    await within(region).findByText('payment-github');
    await user.type(within(region).getByLabelText('搜索同步目标'), 'jenkins');
    await waitFor(() => expect(within(region).queryByText('payment-github')).toBeNull());
    expect(within(region).getByText('ci-jenkins')).toBeTruthy();
  });

  it('shows why a run failed', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '查看 ci-jenkins 的失败原因' }));
    const dialog = await screen.findByRole('dialog', { name: '同步失败：ci-jenkins' });
    expect(within(dialog).getByText('凭据无效或权限不足')).toBeTruthy();
    expect(within(dialog).getByText(/Invalid password\/token/)).toBeTruthy();
    expect(within(dialog).getByText('下一次重试')).toBeTruthy();
  });

  it('adds a GitHub target after testing the connection', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '添加同步目标' }));
    const dialog = await screen.findByRole('dialog', { name: '添加同步目标' });
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('格式为 所有者/仓库名')).toBeTruthy();

    await within(dialog).findByRole('option', { name: 'web-app' });
    await user.selectOptions(within(dialog).getByLabelText('项目'), 'web-app');
    await waitFor(() => expect(within(dialog).getByRole('option', { name: 'prod' })).toBeTruthy());
    await user.selectOptions(within(dialog).getByLabelText('环境'), 'prod');
    await user.type(within(dialog).getByLabelText('名称'), 'web-github');
    await user.type(within(dialog).getByLabelText('仓库'), 'acme/denied');
    await user.type(within(dialog).getByLabelText('访问令牌', { selector: '[type=password]' }), 'ghp_x');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('凭据无效或权限不足')).toBeTruthy();

    const repo = within(dialog).getByLabelText('仓库');
    await user.clear(repo);
    await user.type(repo, 'acme/web-app');
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('连接成功')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加同步目标 web-github')).toBeTruthy();

    const list = await page();
    const row = (await within(list).findByRole('rowheader', { name: 'web-github' })).closest('tr');
    if (!row) throw new Error('no row');
    expect(within(row).getByText('同步中')).toBeTruthy();
    await waitFor(() => expect(within(row).getByText('成功')).toBeTruthy(), { timeout: 5000 });
  });

  it('keeps the saved credential when changing a target', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '修改 edge-worker' }));
    const dialog = await screen.findByRole('dialog', { name: '修改同步目标' });
    expect(within(dialog).getByText('shared / prod / ai')).toBeTruthy();
    expect(within(dialog).getByText('留空则保留已保存的凭据')).toBeTruthy();
    const script = within(dialog).getByLabelText('Worker 名称');
    await user.clear(script);
    await user.type(script, 'edge-v2');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存同步目标 edge-worker')).toBeTruthy();
    expect(await screen.findByText('edge-v2')).toBeTruthy();
  });

  it('deletes a target, optionally with the keys it pushed', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '删除 edge-worker' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除同步目标 edge-worker？' });
    expect(within(dialog).getByText(/从平台上删除/)).toBeTruthy();
    await user.click(within(dialog).getByRole('checkbox', { name: '同时删除 EnvArk 推送过的密钥' }));
    expect(within(dialog).getByText(/保留在平台上/)).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '删除' }));
    expect(await screen.findByText('已删除同步目标 edge-worker')).toBeTruthy();
    const list = await page();
    await waitFor(() => expect(within(list).queryByRole('rowheader', { name: 'edge-worker' })).toBeNull());
  });

  it('refuses deleting an environment a target is bound to', async () => {
    const { user } = renderApp(`/o/${ORG}/projects/web-app/e/prod`);
    await user.click(await screen.findByRole('button', { name: '删除环境' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除环境 prod？' });
    await user.type(within(dialog).getByRole('textbox'), 'prod');
    await user.click(within(dialog).getByRole('button', { name: '删除环境' }));
    // The test session is older than 10 minutes: verify again with the password.
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已绑定同步目标，先删除同步目标：ci-jenkins')).toBeTruthy();
  });

  it('is read-only for an auditor', async () => {
    renderApp(PAGE, 'carol');
    const list = await page();
    expect(within(list).getByText('只读')).toBeTruthy();
    expect(within(list).queryByRole('button', { name: '添加同步目标' })).toBeNull();
    expect(within(list).queryByRole('button', { name: '立即同步 payment-github' })).toBeNull();
  });
});
