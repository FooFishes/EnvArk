import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderApp } from '@/features/shell/testing';
import { problem, recordRequests, validationFailed } from '@/test/requests';
import { account, serveMe } from '@/test/session';
import { server } from '@/test/setup';
import { groupSecret } from './TotpSection';

describe('personal settings', () => {
  it('changes the password', async () => {
    const PASSWORD = '/api/v1/me/password';
    server.use(
      http.post(PASSWORD, () => validationFailed({ location: 'body.current', code: 'invalid_credentials' }), {
        once: true,
      }),
      http.post(PASSWORD, () => new HttpResponse(null, { status: 204 })),
    );
    const sent = recordRequests('post', PASSWORD);
    const { user } = renderApp('/profile');
    const login = await screen.findByRole('region', { name: '登录方式' });
    await user.click(within(login).getByRole('button', { name: '修改密码' }));
    await user.type(await screen.findByLabelText('当前密码'), 'wrong-password');
    await user.type(screen.getByLabelText('新密码'), 'short');
    await user.type(screen.getByLabelText('确认新密码'), 'other');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('密码至少 10 位')).toBeTruthy();
    expect(screen.getByText('两次输入的密码不一致')).toBeTruthy();
    expect(sent).toEqual([]);

    await user.clear(screen.getByLabelText('新密码'));
    await user.type(screen.getByLabelText('新密码'), 'a-new-password');
    await user.clear(screen.getByLabelText('确认新密码'));
    await user.type(screen.getByLabelText('确认新密码'), 'a-new-password');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('当前密码不正确')).toBeTruthy();

    await user.clear(screen.getByLabelText('当前密码'));
    await user.type(screen.getByLabelText('当前密码'), 'the-old-password');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改密码')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '修改密码' })).toBeNull());
    expect(sent.map((r) => r.body)).toEqual([
      { current: 'wrong-password', new: 'a-new-password' },
      { current: 'the-old-password', new: 'a-new-password' },
    ]);
  });

  it('names the identity provider of a user without a password', async () => {
    const idp = { id: 'authentik-id', name: 'Authentik' };
    serveMe(account('bob', { has_password: false, idp }));
    renderApp('/profile', 'bob');
    const login = await screen.findByRole('region', { name: '登录方式' });
    expect(within(login).getByText('Authentik')).toBeTruthy();
    expect(within(login).getByText('单点登录')).toBeTruthy();
    expect(within(login).queryByRole('button', { name: '修改密码' })).toBeNull();
  });

  it('shows the language, which the account learns from the first browser', async () => {
    renderApp('/profile');
    expect(((await screen.findByLabelText('语言')) as HTMLSelectElement).value).toBe('zh-CN');
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['简体中文', 'English']);
  });

  it('binds an authenticator app', async () => {
    const { user } = renderApp('/profile');
    await user.click(await screen.findByRole('button', { name: '绑定' }));
    const dialog = await screen.findByRole('dialog', { name: '绑定 TOTP' });
    expect(within(dialog).getByTitle('TOTP 二维码')).toBeTruthy();
    // The key is for apps that cannot scan, so it stays folded until asked for.
    expect(within(dialog).queryByText('JBSW Y3DP EHPK 3PXP')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '手动输入密钥' }));
    expect(await within(dialog).findByText('JBSW Y3DP EHPK 3PXP')).toBeTruthy();

    await user.type(within(dialog).getByLabelText('验证码'), '000000');
    await user.click(within(dialog).getByRole('button', { name: '绑定' }));
    expect(await within(dialog).findByText('验证码错误')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('验证码'));
    await user.type(within(dialog).getByLabelText('验证码'), '123456');
    await user.click(within(dialog).getByRole('button', { name: '绑定' }));
    expect(await screen.findByText('已绑定 TOTP')).toBeTruthy();
    expect(await screen.findByText('已绑定')).toBeTruthy();
  });

  it('asks for the password again before removing the authenticator app', async () => {
    let verified = false;
    server.use(
      http.delete('/api/v1/me/totp', () =>
        verified ? new HttpResponse(null, { status: 204 }) : problem(401, 'reauth_required'),
      ),
      http.post('/api/v1/auth/reauth', async ({ request }) => {
        const body = (await request.json()) as { password?: string };
        if (body.password !== 'envark-demo') return problem(401, 'invalid_credentials');
        verified = true;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { user } = renderApp('/profile', 'carol');
    await user.click(await screen.findByRole('button', { name: '解绑' }));
    const confirm = await screen.findByRole('alertdialog', { name: '解绑 TOTP？' });
    await user.click(within(confirm).getByRole('button', { name: '解绑' }));

    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'nope');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await within(reauth).findByText('密码不正确')).toBeTruthy();

    await user.clear(within(reauth).getByLabelText('密码'));
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已解绑 TOTP')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
  });

  it('groups the secret by four', () => {
    expect(groupSecret('JBSWY3DPEHPK3PXP')).toBe('JBSW Y3DP EHPK 3PXP');
    expect(groupSecret('ABCDEF')).toBe('ABCD EF');
  });
});
