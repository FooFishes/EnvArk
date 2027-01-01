import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AuthorizedAgent } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { session } from '@/test/session';
import { server } from '@/test/setup';

const slow = { timeout: 3000 };
const REQUEST = '/api/v1/auth/agents/requests/:request';
const INPUT = '/api/v1/agent-inputs/:input';

/** Leaving for the agent's address would load another page. */
function stubLeaving() {
  const assign = vi.fn();
  vi.spyOn(window.location, 'assign').mockImplementation(assign);
  return assign;
}

afterEach(() => vi.restoreAllMocks());

describe('授权 Agent', () => {
  it('lets a verified agent into the chosen environments, read-only unless told otherwise', async () => {
    const assign = stubLeaving();
    const sent = recordRequests('post', `${REQUEST}/allow`);
    const { user } = renderApp('/agents/authorize?request=claude');
    expect(await screen.findByRole('heading', { name: '允许 Claude 访问 EnvArk？' }, slow)).toBeTruthy();
    expect(screen.getByText('已验证')).toBeTruthy();
    expect(screen.queryByText(/才应允许/)).toBeNull();
    expect(screen.getByRole('checkbox', { name: '允许写入' }).getAttribute('aria-checked')).toBe('false');

    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByText('至少选择一个项目')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.click(await screen.findByRole('checkbox', { name: /^payment-api/ }));
    const envs = screen.getByRole('group', { name: 'payment-api 的环境' });
    expect(within(envs).getByRole('button', { name: '全部环境' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(envs).getByRole('button', { name: 'dev' }));
    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByRole('heading', { name: '已允许' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([
      {
        org: ORG,
        write: false,
        manage: false,
        projects: [{ project: 'payment-api', environments: ['dev'] }],
      },
    ]);
    expect(assign).toHaveBeenCalledWith('/profile?code=mock');
  });

  it('warns about a program on this computer and passes on 允许写入', async () => {
    stubLeaving();
    const sent = recordRequests('post', `${REQUEST}/allow`);
    const { user } = renderApp('/agents/authorize?request=local');
    expect(await screen.findByText('未验证，名称由对方自己填写', undefined, slow)).toBeTruthy();
    expect(screen.getByText(/授权会交给这台电脑上的程序/)).toBeTruthy();
    await user.click(await screen.findByRole('checkbox', { name: /^payment-api/ }));
    await user.click(screen.getByRole('checkbox', { name: '允许写入' }));
    await user.click(screen.getByRole('button', { name: '允许' }));
    await screen.findByRole('heading', { name: '已允许' });
    expect(sent.map((r) => r.body)).toEqual([
      { org: ORG, write: true, manage: false, projects: [{ project: 'payment-api', environments: null }] },
    ]);
  });

  it('lets an agent into every project', async () => {
    stubLeaving();
    const sent = recordRequests('post', `${REQUEST}/allow`);
    const { user } = renderApp('/agents/authorize?request=claude');
    expect(((await screen.findByRole('radio', { name: '指定项目' }, slow)) as HTMLInputElement).checked).toBe(
      true,
    );
    await screen.findByRole('checkbox', { name: /^payment-api/ });
    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByText('至少选择一个项目')).toBeTruthy();

    await user.click(screen.getByRole('radio', { name: '全部项目' }));
    expect(screen.queryByText('至少选择一个项目')).toBeNull();
    expect(screen.queryByRole('checkbox', { name: /^payment-api/ })).toBeNull();
    expect(screen.getByText(/包括以后新建的/)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '允许' }));
    await screen.findByRole('heading', { name: '已允许' });
    expect(sent.map((r) => r.body)).toEqual([{ org: ORG, write: false, manage: false, projects: null }]);
  });

  it('offers managing the organization only with every project', async () => {
    stubLeaving();
    const sent = recordRequests('post', `${REQUEST}/allow`);
    const { user } = renderApp('/agents/authorize?request=claude');
    await user.click(await screen.findByRole('radio', { name: '全部项目' }, slow));
    await user.click(screen.getByRole('checkbox', { name: '允许管理组织' }));
    expect(screen.getByText(/未允许写入时只能查看/)).toBeTruthy();
    // Going back to chosen projects takes it away again.
    await user.click(screen.getByRole('radio', { name: '指定项目' }));
    const manage = screen.getByRole('checkbox', { name: '允许管理组织' });
    expect(manage.getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText('需要选择全部项目')).toBeTruthy();
    await user.click(screen.getByRole('radio', { name: '全部项目' }));
    await user.click(screen.getByRole('button', { name: '允许' }));
    await screen.findByRole('heading', { name: '已允许' });
    expect(sent.map((r) => r.body)).toEqual([{ org: ORG, write: false, manage: true, projects: null }]);
  });

  it('refuses an agent', async () => {
    const assign = stubLeaving();
    const { user } = renderApp('/agents/authorize?request=claude');
    await user.click(await screen.findByRole('button', { name: '拒绝' }, slow));
    expect(await screen.findByRole('heading', { name: '已拒绝' })).toBeTruthy();
    expect(assign).toHaveBeenCalledWith('/profile?error=access_denied');
  });

  it('says why an agent cannot connect', async () => {
    renderApp('/agents/authorize?error=agent_redirect_invalid');
    expect(await screen.findByText('返回地址与此 Agent 登记的不一致', undefined, slow)).toBeTruthy();
    expect(screen.queryByRole('button', { name: '允许' })).toBeNull();
  });

  it('says that a request ran out', async () => {
    renderApp('/agents/authorize?request=gone');
    expect(await screen.findByText('授权请求已过期', undefined, slow)).toBeTruthy();
  });

  it('comes back after login with the request', async () => {
    const { router } = renderApp('/agents/authorize?request=claude');
    session.end();
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: '/agents/authorize?request=claude' });
  });
});

describe('为 Agent 填写密钥', () => {
  it('saves every value, hidden while typed', async () => {
    const sent = recordRequests('post', INPUT);
    const { user } = renderApp('/agents/input/demo');
    const first = (await screen.findByLabelText(/STRIPE_SECRET_KEY/, undefined, slow)) as HTMLInputElement;
    expect(first.type).toBe('password');
    expect(screen.getByText('替换现有值')).toBeTruthy();
    await user.type(first, 'sk_test_1');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('请填写值')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.type(screen.getByLabelText(/STRIPE_WEBHOOK_SECRET/), 'whsec_1');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByRole('heading', { name: '已保存' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ values: ['sk_test_1', 'whsec_1'] }]);
    expect(document.body.textContent).not.toContain('sk_test_1');
  });

  it('keeps the lines of a pasted value', async () => {
    const sent = recordRequests('post', INPUT);
    const { user } = renderApp('/agents/input/protected');
    const field = await screen.findByLabelText(/SMTP_PASSWORD/, undefined, slow);
    fireEvent.paste(field, { clipboardData: { getData: () => 'line 1\r\nline 2\n' } });
    const area = (await screen.findByLabelText(/SMTP_PASSWORD/)) as HTMLTextAreaElement;
    expect(area.tagName).toBe('TEXTAREA');
    expect(area.value).toBe('line 1\nline 2\n');
    await user.click(screen.getByRole('button', { name: '提交审批' }));
    expect(await screen.findByRole('heading', { name: '已提交审批' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ values: ['line 1\nline 2\n'] }]);
  });

  it('declines', async () => {
    const { user } = renderApp('/agents/input/demo');
    await user.click(await screen.findByRole('button', { name: '拒绝填写' }, slow));
    expect(await screen.findByRole('heading', { name: '已拒绝' })).toBeTruthy();
  });

  it('is closed to other users', async () => {
    server.use(http.get(INPUT, () => problem(403, 'agent_input_other_user')));
    renderApp('/agents/input/demo');
    expect(await screen.findByText('此页面只能由授权该 Agent 的用户打开', undefined, slow)).toBeTruthy();
  });
});

describe('确认 Agent 准备的操作', () => {
  const ACTION = '/api/v1/agent-actions/:action';

  it('shows exactly what would happen and runs it once confirmed', async () => {
    const sent = recordRequests('post', ACTION);
    const { user } = renderApp('/agents/confirm/delete');
    expect(await screen.findByRole('heading', { name: '删除密钥' }, slow)).toBeTruthy();
    expect(screen.getByText('/payment/STRIPE_OLD_KEY')).toBeTruthy();
    expect(screen.getByText('迁移到新的 Stripe 密钥后，这两个键不再被引用')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '删除密钥' }));
    expect(await screen.findByRole('heading', { name: '已完成' })).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ secrets: {} }]);
  });

  it('takes a secret, hidden while typed', async () => {
    const sent = recordRequests('post', ACTION);
    const { user } = renderApp('/agents/confirm/database');
    const field = (await screen.findByLabelText('密码', undefined, slow)) as HTMLInputElement;
    expect(field.type).toBe('password');
    await user.click(screen.getByRole('button', { name: '添加数据库连接' }));
    expect(await screen.findByText('请填写')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(field, 'pg-admin-1');
    await user.click(screen.getByRole('button', { name: '添加数据库连接' }));
    await screen.findByRole('heading', { name: '已完成' });
    expect(sent.map((r) => r.body)).toEqual([{ secrets: { password: 'pg-admin-1' } }]);
  });

  it('shows a secret of the result once', async () => {
    const { user } = renderApp('/agents/confirm/approle');
    await user.click(await screen.findByRole('button', { name: '新建 AppRole' }, slow));
    expect(await screen.findByText('mock-approle-secret')).toBeTruthy();
    expect(screen.getByText(/只显示一次/)).toBeTruthy();
  });

  it('asks for the password again and goes on', async () => {
    let fresh = false;
    server.use(
      http.post(ACTION, () => (fresh ? undefined : problem(403, 'reauth_required'))),
      http.post('/api/v1/auth/reauth', () => {
        fresh = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderApp('/agents/confirm/delete');
    await user.click(await screen.findByRole('button', { name: '删除密钥' }, slow));
    const dialog = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(dialog).getByLabelText('密码'), 'correct horse');
    await user.click(within(dialog).getByRole('button', { name: '验证' }));
    expect(await screen.findByRole('heading', { name: '已完成' })).toBeTruthy();
  });

  it('refuses', async () => {
    const { user } = renderApp('/agents/confirm/delete');
    await user.click(await screen.findByRole('button', { name: '拒绝' }, slow));
    expect(await screen.findByRole('heading', { name: '已拒绝' })).toBeTruthy();
  });

  it('says why a page cannot be used', async () => {
    renderApp('/agents/confirm/gone');
    expect(await screen.findByText('请求不存在', undefined, slow)).toBeTruthy();
  });
});

describe('个人设置的已授权的 Agent', () => {
  it('lists them and revokes one', async () => {
    const { user } = renderApp('/profile');
    const list = await screen.findByRole('region', { name: '已授权的 Agent' }, slow);
    expect(await within(list).findByText(/payment-api（dev、staging）、web-console/)).toBeTruthy();
    const row = within(list).getByTitle('Cursor').closest('li') as HTMLElement;
    expect(within(row).getByText('只读')).toBeTruthy();
    expect(within(row).getByText(/全部项目/)).toBeTruthy();
    await user.click(within(row).getByRole('button', { name: '撤销' }));
    const dialog = await screen.findByRole('alertdialog', { name: '撤销 Cursor 的授权？' });
    await user.click(within(dialog).getByRole('button', { name: '撤销' }));
    await waitFor(() => expect(within(list).queryByTitle('Cursor')).toBeNull());
    expect(within(list).getByTitle('claude.ai')).toBeTruthy();
  });

  it('changes what one may do', async () => {
    const sent = recordRequests('put', '/api/v1/me/agents/:id');
    const { user } = renderApp('/profile');
    const list = await screen.findByRole('region', { name: '已授权的 Agent' }, slow);
    const row = (await within(list).findByTitle('claude.ai')).closest('li') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: '编辑' }));
    const dialog = await screen.findByRole('dialog', { name: '编辑 Claude 的授权' });
    // It opens with what the agent has now.
    const envs = await within(dialog).findByRole('group', { name: 'payment-api 的环境' });
    expect(within(envs).getByRole('button', { name: 'dev' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(dialog).getByRole('checkbox', { name: '允许写入' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    await user.click(within(dialog).getByRole('radio', { name: '全部项目' }));
    await user.click(within(dialog).getByRole('checkbox', { name: '允许管理组织' }));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改 Claude 的授权')).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ write: true, manage: true, projects: null, version: '1' }]);
    expect(await within(row).findByText('可管理组织')).toBeTruthy();
  });

  it('finds a project by name without saving or losing the choice', async () => {
    const sent = recordRequests('put', '/api/v1/me/agents/:id');
    const { user } = renderApp('/profile');
    const list = await screen.findByRole('region', { name: '已授权的 Agent' }, slow);
    const row = (await within(list).findByTitle('claude.ai')).closest('li') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: '编辑' }));
    const dialog = await screen.findByRole('dialog', { name: '编辑 Claude 的授权' });
    const search = await within(dialog).findByRole('textbox', { name: '搜索项目' });
    await user.type(search, 'web-app{Enter}');
    expect(within(dialog).queryByRole('checkbox', { name: /^payment-api/ })).toBeNull();
    await user.click(within(dialog).getByRole('checkbox', { name: /^web-app/ }));
    await user.clear(search);
    expect(
      within(dialog)
        .getByRole('checkbox', { name: /^payment-api/ })
        .getAttribute('aria-checked'),
    ).toBe('true');
    await user.type(search, 'nowhere');
    expect(within(dialog).getByText('没有匹配的项目')).toBeTruthy();
    expect(sent).toEqual([]);
    // Looking for a project alone is nothing to lose; the choice made here is.
    await user.click(within(dialog).getByRole('button', { name: '取消' }));
    expect(await screen.findByRole('alertdialog')).toBeTruthy();
  });

  it('does not offer writing to an agent that asked only to read', async () => {
    const { user } = renderApp('/profile');
    const list = await screen.findByRole('region', { name: '已授权的 Agent' }, slow);
    const row = (await within(list).findByTitle('Cursor')).closest('li') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: '编辑' }));
    const dialog = await screen.findByRole('dialog', { name: '编辑 Cursor 的授权' });
    expect(within(dialog).queryByRole('checkbox', { name: '允许写入' })).toBeNull();
    expect(within(dialog).getByText(/只申请了读取/)).toBeTruthy();
  });

  it('shows a product logo only for a verified host', async () => {
    const agent = (id: string, host?: string): AuthorizedAgent => ({
      id,
      name: 'Claude',
      host,
      org: ORG,
      org_name: 'Acme',
      write: false,
      asks_write: false,
      manage: false,
      version: '1',
      projects: [],
      created_at: '2026-12-01T00:00:00Z',
      last_used_at: '2026-12-01T00:00:00Z',
      expires_at: '2027-03-01T00:00:00Z',
    });
    server.use(
      http.get('/api/v1/me/agents', () =>
        HttpResponse.json({
          agents: [agent('a', 'claude.ai'), agent('b'), agent('c', 'claude.ai.evil.example')],
        }),
      ),
    );
    renderApp('/profile');
    const list = await screen.findByRole('region', { name: '已授权的 Agent' }, slow);
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(3));
    expect(list.querySelectorAll('img')).toHaveLength(1);
  });
});

describe('实例设置的 Agent 接入', () => {
  it('turns the endpoint off and on', async () => {
    const { user } = renderApp(`/o/${ORG}/instance/mcp`);
    const toggle = await screen.findByRole('switch', { name: '开放 Agent 接入' }, slow);
    expect(screen.getByText(/claude mcp add --transport http envark http/)).toBeTruthy();
    await user.click(toggle);
    expect(await screen.findByText('已关闭 Agent 接入')).toBeTruthy();
    await waitFor(() => expect(screen.queryByText(/claude mcp add/)).toBeNull());
    await user.click(toggle);
    expect(await screen.findByText('已开放 Agent 接入')).toBeTruthy();
  });

  it('cannot be turned on without a public address', async () => {
    server.use(
      http.get('/api/v1/instance/mcp', () =>
        HttpResponse.json({ enabled: false, missing: 'public_url_missing', version: 'v1' }),
      ),
    );
    renderApp(`/o/${ORG}/instance/mcp`);
    const toggle = await screen.findByRole('switch', { name: '开放 Agent 接入' }, slow);
    expect(screen.getByText(/ENVARK_PUBLIC_URL/)).toBeTruthy();
    expect(toggle.getAttribute('aria-disabled') ?? toggle.getAttribute('data-disabled')).not.toBeNull();
  });
});
