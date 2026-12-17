import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { db, markVerified } from '@/mocks/handlers';

const page = `/o/${ORG}/instance/admins`;

describe('实例管理员', () => {
  it('adds an instance administrator by username, then removes one', async () => {
    markVerified();
    const { user } = renderApp(page);
    const frame = await screen.findByRole('region', { name: '实例管理员' });
    const alice = await within(frame).findByRole('rowheader', { name: /alice/ });
    expect(within(alice).getByText('你')).toBeTruthy();
    // The only instance administrator cannot be removed.
    expect(within(frame).getByRole('button', { name: '移除 alice' })).toHaveProperty('disabled', true);

    await user.click(within(frame).getByRole('button', { name: '添加实例管理员' }));
    const dialog = await screen.findByRole('dialog', { name: '添加实例管理员' });
    await user.type(within(dialog).getByLabelText('用户名'), 'nobody');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('用户不存在')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('用户名'));
    await user.type(within(dialog).getByLabelText('用户名'), 'bob');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加实例管理员 bob')).toBeTruthy();
    expect(await within(frame).findByRole('rowheader', { name: /bob/ })).toBeTruthy();
    expect(db.users.find((u) => u.username === 'bob')?.instanceAdmin).toBe(true);

    await user.click(within(frame).getByRole('button', { name: '移除 bob' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除实例管理员 bob？' });
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    expect(await screen.findByText('已移除实例管理员 bob')).toBeTruthy();
    await waitFor(() => expect(within(frame).queryByRole('rowheader', { name: /bob/ })).toBeNull());
  });

  it('searches the administrators and keeps the text in the address', async () => {
    const bob = db.users.find((u) => u.username === 'bob');
    if (bob) bob.instanceAdmin = true;
    const { user, router } = renderApp(page);
    const frame = await screen.findByRole('region', { name: '实例管理员' });
    expect(await within(frame).findByRole('rowheader', { name: /bob/ })).toBeTruthy();
    await user.type(within(frame).getByLabelText('搜索实例管理员'), 'ali');
    await waitFor(() => expect(within(frame).queryByRole('rowheader', { name: /bob/ })).toBeNull());
    expect(within(frame).getByRole('rowheader', { name: /alice/ })).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ q: 'ali' });

    await user.type(within(frame).getByLabelText('搜索实例管理员'), 'zzz');
    expect(await within(frame).findByText('没有匹配的实例管理员')).toBeTruthy();
  });
});
