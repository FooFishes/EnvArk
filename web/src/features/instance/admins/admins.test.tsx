import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { InstanceAdmin, InstanceAdminsOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { markVerified } from '@/mocks/handlers';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const page = `/o/${ORG}/instance/admins`;
const ENDPOINT = '/api/v1/instance/admins';

const admin = (username: string, you = false): InstanceAdmin => ({
  id: `${username}-id`,
  username,
  display_name: username,
  email: `${username}@acme.example`,
  disabled: false,
  can_log_in: true,
  you,
});

describe('实例管理员', () => {
  it('adds an instance administrator by username, then removes one', async () => {
    markVerified();
    const granted = recordRequests('post', ENDPOINT);
    const revoked = recordRequests('delete', `${ENDPOINT}/:user`);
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
    expect(granted).toEqual([
      { method: 'POST', path: ENDPOINT, body: { username: 'nobody' } },
      { method: 'POST', path: ENDPOINT, body: { username: 'bob' } },
    ]);

    await user.click(within(frame).getByRole('button', { name: '移除 bob' }));
    const confirm = await screen.findByRole('alertdialog', { name: '移除实例管理员 bob？' });
    await user.click(within(confirm).getByRole('button', { name: '移除' }));
    expect(await screen.findByText('已移除实例管理员 bob')).toBeTruthy();
    await waitFor(() => expect(within(frame).queryByRole('rowheader', { name: /bob/ })).toBeNull());
    expect(revoked).toEqual([{ method: 'DELETE', path: `${ENDPOINT}/bob`, body: undefined }]);
  });

  it('searches the administrators and keeps the text in the address', async () => {
    server.use(
      http.get(ENDPOINT, () =>
        HttpResponse.json<InstanceAdminsOutputBody>({ admins: [admin('alice', true), admin('bob')] }),
      ),
    );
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
