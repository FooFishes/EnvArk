import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { EmailLoginOutputBody, ProvidersOutputBody } from '@/api/gen/types.gen';
import { renderApp } from '@/features/shell/testing';
import { stubPasskeys } from '@/test/passkeys';
import { problem, recordRequests } from '@/test/requests';
import { passkeyPrompt, session } from '@/test/session';
import { server } from '@/test/setup';

const PASSKEY = '/api/v1/auth/passkey';
const EMAIL = '/api/v1/auth/email';

const done = () => new HttpResponse(null, { status: 204 });

function serveWays(over: Partial<ProvidersOutputBody>) {
  server.use(
    http.get('/api/v1/auth/providers', () =>
      HttpResponse.json<ProvidersOutputBody>({
        password: true,
        passkey: true,
        passkey_login: false,
        email_link: false,
        providers: [],
        ...over,
      }),
    ),
  );
}

/** Opens a page as nobody. */
function openAt(path: string) {
  const view = renderApp(path, '');
  return { ...view, path: () => view.router.state.location.pathname };
}

afterEach(() => {
  sessionStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('login with a Passkey alone', () => {
  it('logs in without a username, and can try again after a refusal', async () => {
    const key = stubPasskeys();
    const id = key.register();
    serveWays({ passkey_login: true });
    server.use(
      http.post(`${PASSKEY}/start`, () => passkeyPrompt()),
      http.post(PASSKEY, () => problem(401, 'invalid_passkey'), { once: true }),
      http.post(PASSKEY, () => {
        session.start('bob');
        return done();
      }),
    );
    const sent = recordRequests('post', PASSKEY);
    const { user, path } = openAt('/login?redirect=%2Fprofile');
    const button = await screen.findByRole('button', { name: '使用 Passkey 登录' });
    await user.click(button);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'Passkey 未通过验证');
    await user.click(button);
    await waitFor(() => expect(path()).toBe('/profile'));
    const answer = { credential: expect.objectContaining({ id }) };
    expect(sent.map((r) => r.body)).toEqual([answer, answer]);
  });
});

describe('login with a mailed link', () => {
  it('asks for the email and says where the link went', async () => {
    serveWays({ email_link: true });
    server.use(http.post(EMAIL, done));
    const sent = recordRequests('post', EMAIL);
    const { user } = openAt('/login?redirect=%2Fprofile');
    await user.click(await screen.findByRole('button', { name: '使用邮件链接登录' }));
    expect(screen.queryByLabelText('密码')).toBeNull();
    expect(screen.getByRole('button', { name: '使用密码登录' })).toBeTruthy();
    await user.type(screen.getByLabelText('邮箱'), 'bob');
    await user.click(screen.getByRole('button', { name: '发送登录链接' }));
    expect(await screen.findByText('邮箱格式不正确')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.type(screen.getByLabelText('邮箱'), '@acme.example');
    await user.click(screen.getByRole('button', { name: '发送登录链接' }));
    expect(await screen.findByRole('heading', { name: '查看邮箱' })).toBeTruthy();
    expect(screen.getByText(/bob@acme\.example/)).toBeTruthy();
    expect(sent.map((r) => r.body)).toEqual([{ email: 'bob@acme.example', redirect: '/profile' }]);
  });

  it('uses the link only at a click, then opens the requested page', async () => {
    server.use(
      http.post(`${EMAIL}/login`, () => {
        session.start('bob');
        return HttpResponse.json<EmailLoginOutputBody>({
          mfa_required: false,
          mfa_methods: [],
          username: 'bob',
          redirect: '/profile',
        });
      }),
    );
    const sent = recordRequests('post', `${EMAIL}/login`);
    const { user, path } = openAt('/login/email/t1');
    const button = await screen.findByRole('button', { name: '登录' });
    expect(sent).toEqual([]);
    await user.click(button);
    await waitFor(() => expect(path()).toBe('/profile'));
    expect(sent.map((r) => r.body)).toEqual([{ token: 't1' }]);
  });

  it('asks for the second factor, and says when a link is used up', async () => {
    server.use(
      http.post(
        `${EMAIL}/login`,
        () =>
          HttpResponse.json<EmailLoginOutputBody>({
            mfa_required: true,
            mfa_methods: ['totp'],
            username: 'carol',
          }),
        { once: true },
      ),
      http.post(`${EMAIL}/login`, () => problem(401, 'login_link_invalid')),
    );
    const first = openAt('/login/email/t1');
    await first.user.click(await screen.findByRole('button', { name: '登录' }));
    await waitFor(() => expect(first.path()).toBe('/login/verify'));
    first.unmount();

    const { user, path } = openAt('/login/email/t1');
    await user.click(await screen.findByRole('button', { name: '登录' }));
    expect(await screen.findByText('登录链接已使用或已过期')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '返回登录' }));
    await waitFor(() => expect(path()).toBe('/login'));
  });
});

describe('login without passwords', () => {
  it('keeps a way in for instance administrators', async () => {
    serveWays({ password: false, providers: [{ id: 'authentik-id', name: 'Authentik' }] });
    const { user } = openAt('/login');
    expect(await screen.findByRole('button', { name: '使用 Authentik 登录' })).toBeTruthy();
    await waitFor(() => expect(screen.queryByLabelText('密码')).toBeNull());
    await user.click(screen.getByRole('button', { name: '实例管理员登录' }));
    expect(screen.getByLabelText('密码')).toBeTruthy();
  });
});
