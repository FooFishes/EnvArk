import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type {
  GroupDetailOutputBody,
  GroupMember,
  GroupSummary,
  GroupsOutputBody,
  ScopePreviewOutputBody,
} from '@/api/gen/types.gen';
import { ORG } from '@/features/shell/testing';
import { problem } from '@/test/requests';
import { server } from '@/test/setup';
import { renderMembers, serveMembers, servePolicies } from './testing';

serveMembers();

const POLICIES = `/o/${ORG}/members/policies`;
const GROUPS = `/o/${ORG}/members/groups`;

describe('path policies', () => {
  it('lists policies and filters by subject type', async () => {
    const { user } = renderMembers(POLICIES);
    expect(await screen.findByRole('button', { name: '全部（7）' }, { timeout: 3000 })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '用户（2）' }));
    const table = screen.getByRole('table');
    expect(within(table).getAllByRole('row')).toHaveLength(3);
    expect(within(table).getByText('临时授权：2 天后到期')).toBeTruthy();
    expect(within(table).getByText('OPENAI_API_KEY', { exact: false })).toBeTruthy();
    expect(within(table).getAllByText('读取值')).toHaveLength(2);
  });

  it('previews the keys a scope matches and saves the policy', async () => {
    const ops: GroupSummary = {
      id: 'ops-id',
      name: '运维组',
      description: '',
      member_count: 2,
      role_count: 0,
      policy_count: 0,
      version: 'v1',
    };
    const inGroup = (username: string): GroupMember => ({
      id: `${username}-id`,
      username,
      display_name: username,
      roles: [],
      disabled: false,
      added_at: '2026-01-01T00:00:00Z',
    });
    const previewed: string[] = [];
    server.use(
      http.get('/api/v1/orgs/:org/groups', () => HttpResponse.json<GroupsOutputBody>({ groups: [ops] })),
      http.get('/api/v1/orgs/:org/groups/ops-id', () =>
        HttpResponse.json<GroupDetailOutputBody>({
          group: ops,
          members: [inGroup('bob'), inGroup('dave')],
          roles: [],
          policies: [],
        }),
      ),
      http.get('/api/v1/orgs/:org/scope-preview', ({ request }) => {
        const query = new URL(request.url).searchParams;
        previewed.push(`${query.get('project')} ${query.get('scope')}`);
        const keys = ['API_KEY', 'DB_URL', 'LOG_LEVEL'].map((key) => ({
          environment: 'prod',
          folder: '/',
          key,
        }));
        return HttpResponse.json<ScopePreviewOutputBody>(
          query.get('scope') === 'prod:/*'
            ? { count: 3, environments: ['dev', 'staging', 'prod'], keys }
            : { count: 0, environments: ['dev', 'staging', 'prod'], keys: [] },
        );
      }),
    );
    const posted = servePolicies({ type: 'group', id: 'ops-id', name: '运维组' });
    const { user, router } = renderMembers(
      `${POLICIES}/new?subject_type=group&subject=ops-id&project=payment-api`,
    );
    expect(await screen.findByText('2 名成员：bob、dave', {}, { timeout: 3000 })).toBeTruthy();

    const scope = await screen.findByRole('textbox', { name: '授权范围' });
    await user.type(scope, 'prod/x');
    expect(await screen.findByText('授权范围格式不正确')).toBeTruthy();
    await user.clear(scope);
    await user.type(scope, 'qa:/*');
    expect(await screen.findByText('payment-api 中没有环境 qa')).toBeTruthy();
    await user.clear(scope);
    await user.type(scope, 'prod:/*');

    // Once in the status next to the input, once over the list of keys.
    await waitFor(() => expect(screen.getAllByText('匹配 3 个密钥')).toHaveLength(2));
    expect(previewed.at(-1)).toBe('payment-api prod:/*');
    expect(screen.getByText('DB_URL', { exact: false })).toBeTruthy();

    await user.click(screen.getByRole('checkbox', { name: /^写入/ }));
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已新建路径策略')).toBeTruthy();
    expect(posted.map((r) => r.body)).toEqual([
      {
        subject_type: 'group',
        subject_id: 'ops-id',
        project: 'payment-api',
        scope: 'prod:/*',
        actions: ['list', 'read', 'write'],
      },
    ]);
    await waitFor(() => expect(router.state.location.pathname).toBe(POLICIES));
    expect(await screen.findByRole('button', { name: '全部（1）' })).toBeTruthy();
  });

  it('asks for every step before saving', async () => {
    const posted = servePolicies({ type: 'group', id: 'ops-id', name: '运维组' });
    const { user } = renderMembers(`${POLICIES}/new`);
    await user.click(await screen.findByRole('button', { name: '保存' }, { timeout: 3000 }));
    expect(await screen.findByText('未选择授权对象')).toBeTruthy();
    expect(screen.getByText('未选择项目')).toBeTruthy();
    expect(screen.getByText('未填写授权范围')).toBeTruthy();
    expect(posted).toEqual([]);
  });

  it('revokes a policy after confirming', async () => {
    const { user } = renderMembers(`${POLICIES}?type=user`);
    const [first] = await screen.findAllByRole('button', { name: '收回' }, { timeout: 3000 });
    if (!first) throw new Error('no 收回');
    await user.click(first);
    const dialog = await screen.findByRole('alertdialog', { name: '收回 bob 的路径策略？' });
    await user.click(within(dialog).getByRole('button', { name: '收回' }));
    expect(await screen.findByText('已收回 bob 的路径策略')).toBeTruthy();
    expect(await screen.findByRole('button', { name: '用户（1）' })).toBeTruthy();
  });
});

describe('groups', () => {
  it('adds a member and deletes the group', async () => {
    const { user } = renderMembers(GROUPS);
    await user.click(await screen.findByRole('link', { name: /^运维组/ }, { timeout: 3000 }));
    expect(await screen.findByRole('heading', { name: '运维组' }, { timeout: 3000 })).toBeTruthy();

    await user.type(screen.getByRole('combobox', { name: '添加成员' }), 'zed');
    await user.click(screen.getByRole('button', { name: '添加' }));
    expect(await screen.findByText('不是本组织的用户')).toBeTruthy();

    const input = screen.getByRole('combobox', { name: '添加成员' });
    await user.clear(input);
    await user.type(input, 'car');
    await user.click(await screen.findByRole('option', { name: 'carol' }));
    expect((input as HTMLInputElement).value).toBe('carol');
    await user.click(screen.getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已把 carol 加入 运维组')).toBeTruthy();
    expect(await screen.findByText('3 名成员')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '删除用户组' }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除用户组 运维组？' });
    expect(dialog.textContent).toContain('本组 3 名成员将失去本组授予的 1 个身份与 2 条路径策略');
    await user.click(within(dialog).getByRole('button', { name: '删除用户组' }));
    expect(await screen.findByText('已删除用户组 运维组')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('heading', { name: '运维组' })).toBeNull());
    expect(screen.getByRole('heading', { name: '后端组' })).toBeTruthy();
  });

  it('refuses to delete the group that holds the only 组织管理员 grant', async () => {
    server.use(http.delete('/api/v1/orgs/:org/groups/:group', () => problem(409, 'last_org_admin')));
    const { user } = renderMembers(GROUPS);
    await user.click(await screen.findByRole('link', { name: /^后端组/ }, { timeout: 3000 }));
    await user.click(await screen.findByRole('button', { name: '删除用户组' }, { timeout: 3000 }));
    const dialog = await screen.findByRole('alertdialog', { name: '删除用户组 后端组？' });
    await user.click(within(dialog).getByRole('button', { name: '删除用户组' }));
    expect(await within(dialog).findByText('操作后组织中将没有可登录的组织管理员')).toBeTruthy();
  });
});
