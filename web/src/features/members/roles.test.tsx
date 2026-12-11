import { screen, waitFor, within } from '@testing-library/react';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ORG } from '@/features/shell/testing';
import { server } from '@/test/setup';
import { renderMembers, serveMembers } from './testing';

serveMembers();

const ROLES = `/o/${ORG}/members/roles`;

const checked = (el: HTMLElement) => el.getAttribute('aria-checked') === 'true';
const locked = (el: HTMLElement) =>
  el.hasAttribute('data-disabled') || el.getAttribute('aria-disabled') === 'true';

describe('roles', () => {
  it('lists built-in and custom roles', async () => {
    const { user } = renderMembers(ROLES);
    expect(await screen.findByRole('button', { name: '全部（5）' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.getByRole('button', { name: '内置（4）' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '自定义（1）' }));
    const table = screen.getByRole('table');
    expect(within(table).getByRole('link', { name: '发版负责人' })).toBeTruthy();
    expect(within(table).getByText('运维组')).toBeTruthy();
    expect(within(table).queryByRole('link', { name: '组织管理员' })).toBeNull();
  });

  it('checks 查看 along with 修改 and saves, keeping items this phase hides', async () => {
    const puts: unknown[] = [];
    server.use(
      http.put('/api/v1/orgs/:org/roles/:role', async ({ request }) => {
        puts.push(await request.clone().json());
        return undefined;
      }),
    );
    const { user } = renderMembers(ROLES);
    await user.click(await screen.findByRole('link', { name: '发版负责人' }, { timeout: 3000 }));

    const edit = await screen.findByRole('checkbox', { name: '用户组 修改' });
    const view = screen.getByRole('checkbox', { name: '用户组 查看' });
    expect(checked(view)).toBe(false);
    // KMS and 审批 are not delivered: their rows are not offered.
    expect(screen.queryByRole('checkbox', { name: 'KMS 修改' })).toBeNull();
    expect(checked(screen.getByRole('checkbox', { name: '项目与环境 查看' }))).toBe(true);

    await user.click(edit);
    expect(checked(edit)).toBe(true);
    expect(checked(view)).toBe(true);
    expect(locked(view)).toBe(true);
    expect(screen.getByText('随「修改」勾选')).toBeTruthy();
    expect(screen.getByText('1 项未保存的改动')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存 1 项改动')).toBeTruthy();
    expect(puts[0]).toMatchObject({
      name: '发版负责人',
      permissions: {
        groups: { kms: 'edit' },
        items: {
          'approvals.requests': 'edit',
          'secrets.projects': 'view',
          'certificates.hosted': 'view',
          'members.groups': 'edit',
        },
      },
    });
    await waitFor(() => expect(screen.queryByText('1 项未保存的改动')).toBeNull());
  });

  it('a checked group locks its items', async () => {
    const { user } = renderMembers(ROLES);
    await user.click(await screen.findByRole('link', { name: '发版负责人' }, { timeout: 3000 }));
    await user.click(await screen.findByRole('checkbox', { name: '审计 查看' }));
    const item = screen.getByRole('checkbox', { name: '审计日志检索 查看' });
    expect(checked(item)).toBe(true);
    expect(locked(item)).toBe(true);
  });

  it('creates a role', async () => {
    const { user, router } = renderMembers(`${ROLES}/new`);
    await user.click(await screen.findByRole('button', { name: '保存' }, { timeout: 3000 }));
    expect(await screen.findByText('名称不能为空')).toBeTruthy();
    await user.type(screen.getByRole('textbox', { name: '名称' }), '值班');
    await user.click(screen.getByRole('checkbox', { name: '审计日志检索 查看' }));
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已新建身份 值班')).toBeTruthy();
    await waitFor(() => expect(router.state.location.pathname).not.toMatch(/\/new$/));
    expect(await screen.findByRole('heading', { name: '值班' })).toBeTruthy();
  });

  it('reports a taken name at the field', async () => {
    const { user } = renderMembers(`${ROLES}/new`);
    await user.type(await screen.findByRole('textbox', { name: '名称' }, { timeout: 3000 }), '发版负责人');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('名称已被占用')).toBeTruthy();
  });

  it('shows built-in roles read only', async () => {
    renderMembers(`${ROLES}/auditor`);
    expect(await screen.findByRole('heading', { name: '审计员' }, { timeout: 3000 })).toBeTruthy();
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '保存' })).toBeNull();
    const view = screen.getByRole('checkbox', { name: '审计 查看' });
    expect(checked(view)).toBe(true);
    expect(locked(view)).toBe(true);
  });
});
