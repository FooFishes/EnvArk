import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import * as flow from './flow';

const withApp = () => localStorage.setItem('envark.mock.github', 'on');

afterEach(() => {
  localStorage.removeItem('envark.mock.github');
  sessionStorage.clear();
  vi.restoreAllMocks();
});

describe('GitHub 授权 in 实例设置', () => {
  it('sends the chosen owner and scope to GitHub', async () => {
    const post = vi.spyOn(flow, 'postManifest').mockImplementation(() => {});
    const { user } = renderApp(`/o/${ORG}/instance/github`);
    await user.click(await screen.findByRole('radio', { name: 'GitHub 组织' }));
    await user.click(screen.getByRole('button', { name: '前往 GitHub 创建' }));
    expect(await screen.findByText('GitHub 组织名仅限字母、数字与连字符（-）')).toBeTruthy();
    await user.type(screen.getByLabelText('GitHub 组织名'), 'acme');
    await user.click(screen.getByRole('radio', { name: '任何 GitHub 账号' }));
    await user.click(screen.getByRole('button', { name: '前往 GitHub 创建' }));
    await waitFor(() => expect(post).toHaveBeenCalled());
    expect(post.mock.calls[0]?.[0]).toContain('/organizations/acme/settings/apps/new');
    expect(post.mock.calls[0]?.[1]).toContain('"public":true');
    expect(flow.rememberedOrg()).toBe(ORG);
  });

  it('stores the app GitHub created, and removes it', async () => {
    flow.rememberOrg(ORG);
    const { user, router } = renderApp('/github/registered?state=mock&code=123');
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/instance/github`));
    expect(await screen.findByText('EnvArk acme')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '移除 GitHub App' }));
    const dialog = await screen.findByRole('alertdialog');
    await user.click(within(dialog).getByRole('button', { name: '移除' }));
    expect(await screen.findByRole('button', { name: '前往 GitHub 创建' })).toBeTruthy();
  });

  it('explains a request that expired', async () => {
    renderApp('/github/registered?state=old&code=x');
    expect(await screen.findByText('请求已过期，或不是由当前用户发起的')).toBeTruthy();
  });
});

describe('connecting repositories', () => {
  it('connects the picked ones and returns to 同步目标', async () => {
    withApp();
    const { user, router } = renderApp('/github/authorized?state=mock&code=mock');
    const known = await screen.findByRole('checkbox', { name: 'acme/payment-api' });
    expect(known.getAttribute('aria-checked')).toBe('true');
    expect(screen.getByRole('button', { name: '连接' }).hasAttribute('disabled')).toBe(true);
    await user.click(screen.getByRole('checkbox', { name: 'acme/web-app' }));
    await user.click(screen.getByRole('button', { name: '连接' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/sync`));
    await user.click(await screen.findByRole('button', { name: 'GitHub 仓库' }));
    const dialog = await screen.findByRole('dialog', { name: 'GitHub 仓库' });
    await user.click(await within(dialog).findByRole('button', { name: '断开 acme/web-app' }));
    await waitFor(() => expect(within(dialog).queryByText('acme/web-app')).toBeNull());
    expect(within(dialog).getByText('acme/payment-api')).toBeTruthy();
  });

  it('offers to install the app when there is nothing to connect', async () => {
    withApp();
    renderApp('/github/authorized?state=mock&code=none');
    expect(await screen.findByRole('link', { name: '在 GitHub 上安装' })).toBeTruthy();
  });

  it('waits for the owner of a GitHub organization', async () => {
    renderApp('/github/installed?setup_action=request');
    expect(await screen.findByText('等待批准')).toBeTruthy();
  });
});

describe('a GitHub target', () => {
  it('pushes with the app, and needs a token to go back to one', async () => {
    withApp();
    const { user } = renderApp(`/o/${ORG}/sync`);
    await user.click(await screen.findByRole('button', { name: '添加同步目标' }));
    let dialog = await screen.findByRole('dialog', { name: '添加同步目标' });
    const app = within(dialog).getByRole('radio', { name: 'GitHub 授权' });
    await waitFor(() => expect((app as HTMLInputElement).checked).toBe(true));
    expect(within(dialog).queryByLabelText('访问令牌', { selector: 'input[type=password]' })).toBeNull();
    await within(dialog).findByRole('option', { name: 'web-app' });
    await user.selectOptions(within(dialog).getByLabelText('项目'), 'web-app');
    await within(dialog).findByRole('option', { name: 'prod' });
    await user.selectOptions(within(dialog).getByLabelText('环境'), 'prod');
    await user.type(within(dialog).getByLabelText('名称'), 'web-app-github');
    await user.selectOptions(within(dialog).getByLabelText('仓库'), 'acme/payment-api');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加同步目标 web-app-github')).toBeTruthy();

    await user.click(await screen.findByRole('button', { name: '修改 web-app-github' }));
    dialog = await screen.findByRole('dialog', { name: '修改同步目标' });
    await waitFor(() =>
      expect((within(dialog).getByLabelText('仓库') as HTMLSelectElement).value).toBe('501'),
    );
    await user.click(within(dialog).getByRole('radio', { name: '访问令牌' }));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('不能为空')).toBeTruthy();
  });

  it('needs a token while the instance has no app', async () => {
    const { user } = renderApp(`/o/${ORG}/sync`);
    await user.click(await screen.findByRole('button', { name: '添加同步目标' }));
    const dialog = await screen.findByRole('dialog', { name: '添加同步目标' });
    expect(await within(dialog).findByText(/管理员需先在实例设置中创建 GitHub App/)).toBeTruthy();
    expect((within(dialog).getByRole('radio', { name: 'GitHub 授权' }) as HTMLInputElement).disabled).toBe(
      true,
    );
    expect(screen.queryByRole('button', { name: 'GitHub 仓库' })).toBeNull();
  });
});
