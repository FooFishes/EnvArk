import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type {
  AppRole,
  AppRoleDetailOutputBody,
  MachinesOutputBody,
  MetaOutputBody,
  TrustRule,
} from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';
import { renderMembers, servePolicies } from '../testing';
import { serveMachines } from './testing';

serveMachines();

const MACHINES = `/o/${ORG}/members/machines`;

/** Opens a machine identity from the list. */
async function openMachine(name: string, as?: 'alice' | 'carol') {
  const view = renderMembers(MACHINES, as);
  await view.user.click(await screen.findByRole('link', { name }, { timeout: 3000 }));
  return view;
}

describe('machine identities', () => {
  it('lists AppRoles and trust rules with their state', async () => {
    renderMembers(MACHINES);
    const roles = await screen.findByRole('region', { name: 'AppRole' }, { timeout: 3000 });
    const role = (name: string) => within(roles).getByRole('link', { name }).closest('tr') as HTMLElement;
    expect(within(role('jenkins-deploy')).getByText('ar_7Kq2Wm9x')).toBeTruthy();
    expect(within(role('jenkins-deploy')).getByText('3 / 12')).toBeTruthy();
    expect(within(role('jenkins-deploy')).getByText('正常')).toBeTruthy();
    expect(within(role('envarkd-prod-01')).getByText(/天后到期$/)).toBeTruthy();
    expect(within(role('envarkd-staging')).getByText('续期次数已用完')).toBeTruthy();
    expect(within(role('legacy-cron')).getByText('已过期')).toBeTruthy();

    const rules = screen.getByRole('region', { name: 'OIDC 联邦认证' });
    const web = within(rules).getByRole('link', { name: 'gha-web-app' }).closest('tr') as HTMLElement;
    expect(within(web).getByText('main、release/*')).toBeTruthy();
    expect(within(web).getByText('GitHub Actions')).toBeTruthy();
    expect(within(web).getByText('—')).toBeTruthy();
    expect(screen.getByRole('link', { name: '机器身份' }).getAttribute('aria-current')).toBe('page');
  });

  it('explains empty lists and offers to create the first one', async () => {
    server.use(
      http.get('/api/v1/orgs/:org/machines', () => HttpResponse.json({ approles: [], trust_rules: [] })),
    );
    const { user } = renderMembers(MACHINES);
    const roles = await screen.findByRole('region', { name: 'AppRole' }, { timeout: 3000 });
    expect(within(roles).getByText('暂无 AppRole')).toBeTruthy();
    expect(within(roles).queryByRole('table')).toBeNull();
    const rules = screen.getByRole('region', { name: 'OIDC 联邦认证' });
    expect(within(rules).getByText('暂无信任规则')).toBeTruthy();
    expect(within(rules).getAllByRole('button', { name: '添加信任规则' })).toHaveLength(1);
    await user.click(within(roles).getByRole('button', { name: '新建 AppRole' }));
    expect(await screen.findByRole('dialog')).toBeTruthy();
  });

  it('creates an AppRole and shows its Secret once', async () => {
    const posted = recordRequests('post', '/api/v1/orgs/:org/approles');
    const { user } = renderMembers(MACHINES);
    await user.click(await screen.findByRole('button', { name: '新建 AppRole' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    const name = within(dialog).getByRole('textbox', { name: '名称' });
    const allowlist = within(dialog).getByRole('textbox', { name: 'IP 白名单' });

    // The IP allowlist is checked before anything is sent.
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('至少填写一个 CIDR 或 IP 地址')).toBeTruthy();
    await user.type(name, 'jenkins-deploy');
    await user.type(allowlist, '10.0.8.0/24{enter}10.0.9.0/33');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('10.0.9.0/33 不是有效的 CIDR 或 IP 地址')).toBeTruthy();
    expect(posted).toHaveLength(0);

    // Names are unique across AppRoles and trust rules.
    await user.clear(allowlist);
    await user.type(allowlist, '10.0.12.7/24');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    expect(await within(dialog).findByText('名称已被占用')).toBeTruthy();

    await user.clear(name);
    await user.type(name, 'ci-mobile-build');
    await user.click(within(dialog).getByRole('button', { name: '新建' }));
    const created = await screen.findByRole('dialog', { name: 'AppRole 已创建' });
    expect(posted.at(-1)?.body).toMatchObject({
      name: 'ci-mobile-build',
      ip_allowlist: ['10.0.12.7/24'],
      max_renewals: 12,
    });
    expect(within(created).getByText('10.0.12.0/24')).toBeTruthy();
    expect(within(created).getByText('12 次')).toBeTruthy();
    expect(within(created).getByText('关闭后无法再次查看 Secret')).toBeTruthy();

    // Dots until 显示; 复制 writes the Secret to the clipboard.
    expect(within(created).getByRole('img', { name: '已隐藏' })).toBeTruthy();
    await user.click(within(created).getByRole('button', { name: '显示 Secret' }));
    const secret = within(created).getByText(/^ars_/).textContent ?? '';
    expect(secret.length).toBeGreaterThan(20);
    await user.click(within(created).getByRole('button', { name: '复制 Secret' }));
    expect(await screen.findByText('已复制')).toBeTruthy();
    expect(await navigator.clipboard.readText()).toBe(secret);

    await user.click(within(created).getByText('关闭', { selector: 'button span' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'AppRole 已创建' })).toBeNull());
    expect(await screen.findByRole('link', { name: 'ci-mobile-build' })).toBeTruthy();
    expect(screen.queryByText(secret)).toBeNull();
  });

  it('deletes an AppRole with its path policies after confirming', async () => {
    const role = (name: string, policy_count: number): AppRole => ({
      id: `${name}-id`,
      name,
      client_id: `ar_${name}`,
      status: 'active',
      ip_allowlist: ['10.0.8.0/24'],
      renewals: 0,
      max_renewals: 12,
      policy_count,
      created_at: '2026-12-01T00:00:00Z',
      secret_created_at: '2026-12-01T00:00:00Z',
      expires_at: '2099-01-01T00:00:00Z',
      version: 'v1',
    });
    let approles = [role('jenkins-deploy', 1), role('nightly-backup', 0)];
    const ENDPOINT = '/api/v1/orgs/:org/approles/jenkins-deploy-id';
    server.use(
      http.get('/api/v1/orgs/:org/machines', () =>
        HttpResponse.json<MachinesOutputBody>({ approles, trust_rules: [] }),
      ),
      http.get(ENDPOINT, () =>
        HttpResponse.json<AppRoleDetailOutputBody>({
          approle: role('jenkins-deploy', 1),
          policies: [
            {
              id: 'policy-id',
              project: { id: 'payment-api-id', name: 'payment-api' },
              scope: 'prod:/*',
              actions: ['list', 'read'],
              created_at: '2026-12-01T00:00:00Z',
            },
          ],
        }),
      ),
      http.delete(ENDPOINT, () => {
        approles = approles.filter((r) => r.name !== 'jenkins-deploy');
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const deleted = recordRequests('delete', '/api/v1/orgs/:org/approles/:approle');
    const { user, router, queryClient } = renderMembers(`${MACHINES}/approles/jenkins-deploy-id`);
    expect(await screen.findByRole('heading', { name: 'jenkins-deploy' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.getByText('payment-api')).toBeTruthy();
    // Leaving the page cancels what it still loads; let it finish first.
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));

    await user.click(screen.getByRole('button', { name: '删除 AppRole' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除 AppRole jenkins-deploy？' });
    expect(dialog.textContent).toContain('它的 1 条路径策略一并删除');
    await user.click(within(dialog).getByRole('button', { name: '删除' }));
    expect(await screen.findByText('已删除 AppRole jenkins-deploy')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).toBe(MACHINES));
    expect(await screen.findByRole('link', { name: 'nightly-backup' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'jenkins-deploy' })).toBeNull());
    expect(deleted).toEqual([
      {
        method: 'DELETE',
        path: `/api/v1/orgs/${ORG}/approles/jenkins-deploy-id`,
        body: undefined,
      },
    ]);
  });

  it('regenerates the Secret and shows the new one', async () => {
    const { user } = await openMachine('envarkd-staging');
    await user.click(await screen.findByRole('button', { name: '重新生成 Secret' }, { timeout: 3000 }));
    const confirm = await screen.findByRole('alertdialog', { name: '重新生成 envarkd-staging 的 Secret？' });
    await user.click(within(confirm).getByRole('button', { name: '重新生成' }));
    const shown = await screen.findByRole('dialog', { name: 'Secret 已重新生成' });
    expect(within(shown).getByText('ar_Hd6yR1vQ')).toBeTruthy();
    await user.click(within(shown).getByText('关闭', { selector: 'button span' }));
    // The renewal count starts over, so the AppRole works again.
    expect(await screen.findByText('已用 0 次，最多 12 次')).toBeTruthy();
    expect(screen.getByText('正常')).toBeTruthy();
  });

  it('adds a trust rule, checking the repository first', async () => {
    const { user } = renderMembers(MACHINES);
    await user.click(await screen.findByRole('button', { name: '添加信任规则' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('dialog');
    expect((within(dialog).getByRole('textbox', { name: 'Issuer' }) as HTMLInputElement).value).toBe(
      'https://token.actions.githubusercontent.com',
    );
    await user.type(within(dialog).getByRole('textbox', { name: '名称' }), 'gha-data-pipeline');
    const repo = within(dialog).getByRole('textbox', { name: '仓库' });
    await user.type(repo, 'data-pipeline');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('格式为 owner/repo')).toBeTruthy();

    await user.clear(repo);
    await user.type(repo, 'acme/data-pipeline');
    const branches = within(dialog).getByRole('textbox', { name: '分支' });
    await user.clear(branches);
    await user.type(branches, 'main, release/*');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加信任规则 gha-data-pipeline')).toBeTruthy();
    const row = (await screen.findByRole('link', { name: 'gha-data-pipeline' })).closest('tr') as HTMLElement;
    expect(within(row).getByText('acme/data-pipeline')).toBeTruthy();
    expect(within(row).getByText('main、release/*')).toBeTruthy();
  });

  it('is read only for the auditor', async () => {
    renderMembers(MACHINES, 'carol');
    expect(await screen.findByRole('link', { name: 'jenkins-deploy' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '新建 AppRole' })).toBeNull();
    expect(screen.queryByRole('button', { name: '添加信任规则' })).toBeNull();
  });

  it('shows no edit controls on a trust rule to the auditor', async () => {
    await openMachine('gha-web-app', 'carol');
    expect(await screen.findByRole('heading', { name: 'gha-web-app' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '编辑' })).toBeNull();
    expect(screen.queryByRole('button', { name: '删除信任规则' })).toBeNull();
  });

  it('is forbidden without permission', async () => {
    renderMembers(MACHINES, 'dave');
    expect(await screen.findByText('无权访问', {}, { timeout: 3000 })).toBeTruthy();
  });

  it('hides the tab until the server delivers machine identities', async () => {
    server.use(
      http.get('/api/v1/meta', () =>
        HttpResponse.json<MetaOutputBody>({
          version: 'dev (mock)',
          api_version: 1,
          initialized: true,
          sealed: false,
          registration: false,
          mcp: false,
          capabilities: ['secrets', 'audit', 'org_settings', 'members'],
        }),
      ),
    );
    renderMembers(`/o/${ORG}/members/users`);
    expect(await screen.findByRole('link', { name: '用户组' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByRole('link', { name: '机器身份' })).toBeNull();
  });
});

describe('path policies for machine identities', () => {
  it('grants a trust rule a path policy', async () => {
    const rule: TrustRule = {
      id: 'gha-payment-api-id',
      name: 'gha-payment-api',
      provider: 'github',
      issuer: 'https://token.actions.githubusercontent.com',
      audience: 'envark',
      repository: 'acme/payment-api',
      branches: ['main'],
      environment: '',
      policy_count: 0,
      created_at: '2026-12-01T00:00:00Z',
      version: 'v1',
    };
    server.use(
      http.get('/api/v1/orgs/:org/machines', () =>
        HttpResponse.json<MachinesOutputBody>({ approles: [], trust_rules: [rule] }),
      ),
    );
    const posted = servePolicies({ type: 'machine', kind: 'oidc', id: rule.id, name: rule.name });
    const { user, router } = renderMembers(
      `/o/${ORG}/members/policies/new?subject_type=machine&subject=${rule.id}&project=payment-api`,
    );
    const machineChip = await screen.findByRole('button', { name: '机器身份' }, { timeout: 3000 });
    expect(machineChip.getAttribute('aria-pressed')).toBe('true');
    await user.type(await screen.findByRole('textbox', { name: '授权范围' }), 'prod:/*');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已新建路径策略')).toBeTruthy();
    expect(posted.map((r) => r.body)).toEqual([
      {
        subject_type: 'machine',
        subject_id: rule.id,
        project: 'payment-api',
        scope: 'prod:/*',
        actions: ['list', 'read'],
      },
    ]);

    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/members/policies`));
    await user.click(await screen.findByRole('button', { name: '机器身份（1）' }));
    const table = screen.getByRole('table');
    expect(within(table).getAllByRole('row')).toHaveLength(2);
    expect(within(table).getByRole('link', { name: 'gha-payment-api' })).toBeTruthy();
    expect(within(table).getByText('OIDC 信任规则')).toBeTruthy();
  });

  it('asks for the machine identity when none is chosen', async () => {
    const { user } = renderMembers(`/o/${ORG}/members/policies/new?subject_type=machine`);
    expect(await screen.findByText('选择机器身份', {}, { timeout: 3000 })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('未选择授权对象')).toBeTruthy();
  });
});
