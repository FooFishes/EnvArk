import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { renderApp } from '@/features/shell/testing';
import { problem, recordRequests, validationFailed } from '@/test/requests';
import { account, serveMe } from '@/test/session';
import { server } from '@/test/setup';

const EMAIL = '/api/v1/me/email';
const CODE = '/api/v1/me/email/code';

const done = () => new HttpResponse(null, { status: 204 });

describe('邮箱 in personal settings', () => {
  it('confirms the identity before the dialog opens when the login is not recent', async () => {
    const bob = account('bob', { reauth_required: true });
    serveMe(bob);
    server.use(
      http.post('/api/v1/auth/reauth', () => {
        bob.reauth_required = false;
        return done();
      }),
    );
    const { user } = renderApp('/profile', 'bob');
    await user.click(await screen.findByRole('button', { name: '修改邮箱' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    expect(screen.queryByRole('dialog', { name: '修改邮箱' })).toBeNull();
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByRole('dialog', { name: '修改邮箱' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '重新验证身份' })).toBeNull());
  });

  it('asks again when the login stops being recent while the dialog is open', async () => {
    serveMe(account('bob'));
    server.use(
      http.post(CODE, () => problem(403, 'reauth_required'), { once: true }),
      http.post(CODE, done),
      http.post('/api/v1/auth/reauth', done),
      http.put(EMAIL, () => validationFailed({ location: 'body.code', code: 'invalid_email_code' }), {
        once: true,
      }),
      http.put(EMAIL, done),
    );
    const started = recordRequests('post', CODE);
    const confirmed = recordRequests('put', EMAIL);
    const { user } = renderApp('/profile', 'bob');
    await user.click(await screen.findByRole('button', { name: '修改邮箱' }));
    let dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    const input = within(dialog).getByLabelText('邮箱');
    expect(input).toHaveProperty('value', 'bob@acme.example');
    // Nothing to send or save yet.
    expect(within(dialog).getByRole('button', { name: '发送验证码' })).toHaveProperty('disabled', true);
    expect(within(dialog).getByRole('button', { name: '保存' })).toHaveProperty('disabled', true);

    await user.clear(input);
    await user.type(input, 'bob at new.example');
    await user.click(within(dialog).getByRole('button', { name: '发送验证码' }));
    expect(await within(dialog).findByText('邮箱格式不正确')).toBeTruthy();
    expect(started).toEqual([]);

    await user.clear(input);
    await user.type(input, ' bob@new.example ');
    await user.click(within(dialog).getByRole('button', { name: '发送验证码' }));
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));

    // The refused request, then the same one again; without the spaces typed around it.
    expect(await screen.findByText('已发送到 bob@new.example')).toBeTruthy();
    expect(started.map((r) => r.body)).toEqual([{ email: 'bob@new.example' }, { email: 'bob@new.example' }]);

    // The same dialog goes on, ready for the code.
    dialog = await screen.findByRole('dialog', { name: '修改邮箱' });
    expect(within(dialog).getByLabelText('邮箱')).toHaveProperty('value', ' bob@new.example ');
    const code = within(dialog).getByLabelText('验证码');
    await waitFor(() => expect(document.activeElement).toBe(code));
    const verify = within(dialog).getByRole('button', { name: '保存' });
    await user.type(code, '123');
    await user.click(verify);
    expect(await within(dialog).findByText('仅限 6 位数字')).toBeTruthy();
    expect(confirmed).toEqual([]);
    await user.type(code, '456');
    await user.click(verify);
    expect(await within(dialog).findByText('验证码错误')).toBeTruthy();
    await user.clear(code);
    await user.type(code, '654321');
    await user.click(verify);
    expect(await screen.findByText('已修改邮箱')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '修改邮箱' })).toBeNull());
    expect(confirmed.map((r) => r.body)).toEqual([{ code: '123456' }, { code: '654321' }]);
  });

  it('says that another account has the email, and wants a new code for another one', async () => {
    serveMe(account('dave', { email: null, email_verified: false }));
    server.use(
      http.post(CODE, done),
      http.put(EMAIL, () => problem(409, 'email_in_use'), { once: true }),
      http.put(EMAIL, done),
    );
    const started = recordRequests('post', CODE);
    const { user } = renderApp('/profile', 'dave');
    await user.click(await screen.findByRole('button', { name: '填写邮箱' }));
    const email = await screen.findByLabelText('邮箱');
    const code = screen.getByLabelText('验证码');
    expect(code).toHaveProperty('disabled', true);
    // Enter asks for the code; the same address gets no other one for a minute.
    await user.type(email, 'bob@acme.example{Enter}');
    expect(await screen.findByRole('button', { name: /^\d+ 秒后重发$/ })).toHaveProperty('disabled', true);
    await user.type(code, '123456');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('此邮箱已被其他账号使用')).toBeTruthy();

    await user.clear(email);
    await user.type(email, 'dave@acme.example');
    expect(code).toHaveProperty('disabled', true);
    expect(screen.getByRole('button', { name: '保存' })).toHaveProperty('disabled', true);
    await user.click(screen.getByRole('button', { name: '发送验证码' }));
    expect(await screen.findByText('已发送到 dave@acme.example')).toBeTruthy();
    expect(code).toHaveProperty('value', '');
    await user.type(code, '654321{Enter}');
    expect(await screen.findByText('已修改邮箱')).toBeTruthy();
    expect(started.map((r) => r.body)).toEqual([
      { email: 'bob@acme.example' },
      { email: 'dave@acme.example' },
    ]);
  });

  it('verifies an email an administrator filled in', async () => {
    serveMe(account('bob', { email_verified: false }));
    server.use(http.post(CODE, done), http.put(EMAIL, done));
    const started = recordRequests('post', CODE);
    const { user } = renderApp('/profile', 'bob');
    expect(await screen.findByText('未验证')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '验证邮箱' }));
    await user.click(await screen.findByRole('button', { name: '发送验证码' }));
    await screen.findByText('已发送到 bob@acme.example');
    await user.type(screen.getByLabelText('验证码'), '123456');
    const dialog = screen.getByRole('dialog', { name: '验证邮箱' });
    await user.click(within(dialog).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已验证邮箱')).toBeTruthy();
    expect(started.map((r) => r.body)).toEqual([{ email: 'bob@acme.example' }]);
  });

  it('removes the email', async () => {
    serveMe(account('bob'));
    server.use(http.delete(EMAIL, done));
    const removed = recordRequests('delete', EMAIL);
    const { user } = renderApp('/profile', 'bob');
    await user.click(await screen.findByRole('button', { name: '修改邮箱' }));
    await user.clear(await screen.findByLabelText('邮箱'));
    await user.click(screen.getByRole('button', { name: '移除' }));
    expect(await screen.findByText('已移除邮箱')).toBeTruthy();
    expect(removed).toHaveLength(1);
  });
});
