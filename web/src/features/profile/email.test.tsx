import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { MeOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const ENDPOINT = '/api/v1/me/email';

const put = (email: string) => ({ method: 'PUT', path: ENDPOINT, body: { email } });

describe('邮箱 in personal settings', () => {
  it('changes the email after the identity is confirmed', async () => {
    const sent = recordRequests('put', ENDPOINT);
    const { user } = renderApp('/profile', 'bob');
    expect(await screen.findByText('bob@acme.example')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '修改邮箱' }));
    const dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    const input = within(dialog).getByLabelText('邮箱');
    expect(input).toHaveProperty('value', 'bob@acme.example');

    await user.clear(input);
    await user.type(input, 'bob at new.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(dialog).findByText('邮箱格式不正确')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.clear(input);
    await user.type(input, ' bob@new.example ');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(within(reauth).getByText('距上次验证已超过 10 分钟，修改邮箱前需重新验证')).toBeTruthy();
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    expect(await screen.findByText('已修改邮箱')).toBeTruthy();
    expect(await screen.findByText('bob@new.example')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
    expect(screen.queryByRole('dialog', { name: '修改邮箱' })).toBeNull();
    // The refused request, then the same one again; without the spaces typed around it.
    expect(sent).toEqual([put('bob@new.example'), put('bob@new.example')]);
  });

  it('fills in a missing email and removes it again', async () => {
    const sent = recordRequests('put', ENDPOINT);
    const { user } = renderApp('/profile', 'dave');
    await user.click(await screen.findByRole('button', { name: '填写邮箱' }));
    let dialog = await screen.findByRole('dialog', { name: '填写邮箱' });
    await user.type(within(dialog).getByLabelText('邮箱'), 'dave@acme.example');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('dave@acme.example')).toBeTruthy();
    expect(sent).toEqual([put('dave@acme.example'), put('dave@acme.example')]);

    // Verified just now: no second verification.
    await user.click(screen.getByRole('button', { name: '修改邮箱' }));
    dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    expect(within(dialog).getByText('留空则移除邮箱')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('邮箱'));
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已移除邮箱')).toBeTruthy();
    expect(await screen.findByRole('button', { name: '填写邮箱' })).toBeTruthy();
    expect(sent.slice(2)).toEqual([put('')]);
  });

  it('shows the email of an identity provider user without a way to change it', async () => {
    server.use(
      http.get('/api/v1/me', () =>
        HttpResponse.json<MeOutputBody>({
          user: {
            id: 'carol-id',
            username: 'carol',
            display_name: 'Carol Wang',
            email: 'carol@acme.example',
            is_instance_admin: false,
            has_password: false,
            totp_enabled: false,
            passkey_enabled: false,
            idp: { id: 'authentik-id', name: 'Authentik' },
          },
          orgs: [{ slug: ORG, name: 'Acme' }],
        }),
      ),
    );
    renderApp('/profile', 'carol');
    expect(await screen.findByText('carol@acme.example')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '修改邮箱' })).toBeNull();
  });
});
