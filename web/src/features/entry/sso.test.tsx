import '@/api/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  LoginResult,
  ProvidersOutputBody,
  SsoCallbackOutputBody,
  SsoStartOutputBody,
} from '@/api/gen/types.gen';
import { routeTree } from '@/routeTree.gen';
import { stubPasskeys } from '@/test/passkeys';
import { problem, recordRequests, validationFailed } from '@/test/requests';
import { passkeyPrompt, session } from '@/test/session';
import { server } from '@/test/setup';
import { ToastProvider } from '@/ui';
import { browser } from './auth';

function renderAt(path: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createRouter({
    routeTree,
    context: { queryClient },
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  render(
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>,
  );
  return { router, user: userEvent.setup() };
}

const pathname = (router: ReturnType<typeof renderAt>['router']) => router.state.location.pathname;

const CALLBACK = '/api/v1/auth/oidc/callback';
/** Where the provider sends the browser back to. */
const RETURN = '/auth/oidc/callback?state=s1&code=c1';

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('single sign-on', () => {
  beforeEach(() => {
    server.use(
      http.get('/api/v1/auth/providers', () =>
        HttpResponse.json<ProvidersOutputBody>({
          password: true,
          passkey: true,
          passkey_login: false,
          email_link: false,
          providers: [
            { id: 'authentik-id', name: 'Authentik' },
            { id: 'keycloak-id', name: 'Keycloak' },
          ],
        }),
      ),
    );
  });

  it('shows a button per identity provider under the password form', async () => {
    renderAt('/login');
    expect(await screen.findByRole('button', { name: '使用 Authentik 登录' })).toBeTruthy();
    expect(screen.getByRole('button', { name: '使用 Keycloak 登录' })).toBeTruthy();
    expect(screen.getByText('或')).toBeTruthy();
  });

  it('sends the browser to the chosen provider', async () => {
    const assign = vi.spyOn(browser, 'assign').mockImplementation(() => {});
    const url = 'https://auth.acme.example/authorize?state=s1';
    server.use(
      http.post('/api/v1/auth/oidc/:provider/start', () =>
        HttpResponse.json<SsoStartOutputBody>({ authorization_url: url }),
      ),
    );
    const sent = recordRequests('post', '/api/v1/auth/oidc/:provider/start');
    const { user } = renderAt(`/login?redirect=${encodeURIComponent('/profile')}`);
    await user.click(await screen.findByRole('button', { name: '使用 Authentik 登录' }));
    await waitFor(() => expect(assign.mock.calls).toEqual([[url]]));
    expect(sent).toEqual([
      { method: 'POST', path: '/api/v1/auth/oidc/authentik-id/start', body: { redirect: '/profile' } },
    ]);
  });

  it('finishes the login and opens the requested page', async () => {
    server.use(
      http.post(CALLBACK, () => {
        session.start('bob');
        return HttpResponse.json<SsoCallbackOutputBody>({
          mfa_required: false,
          mfa_methods: [],
          username: 'bob',
          redirect: '/profile',
        });
      }),
    );
    const sent = recordRequests('post', CALLBACK);
    const { router } = renderAt(RETURN);
    await waitFor(() => expect(pathname(router)).toBe('/profile'));
    expect(sent).toEqual([{ method: 'POST', path: CALLBACK, body: { state: 's1', code: 'c1' } }]);
  });

  it('asks for the second factor after the provider when one is bound', async () => {
    server.use(
      http.post(CALLBACK, () =>
        HttpResponse.json<SsoCallbackOutputBody>({
          mfa_required: true,
          mfa_methods: ['totp'],
          username: 'carol',
          redirect: '/profile',
        }),
      ),
    );
    const { router } = renderAt(RETURN);
    await waitFor(() => expect(pathname(router)).toBe('/login/verify'));
    expect(router.state.location.search).toEqual({ redirect: '/profile' });
    expect(await screen.findByRole('heading', { name: '两步验证' })).toBeTruthy();
    expect(screen.getByText('carol')).toBeTruthy();
  });

  it('refuses an identity no user was added for, and a callback used twice', async () => {
    server.use(
      http.post(CALLBACK, () => problem(403, 'sso_no_account'), { once: true }),
      http.post(CALLBACK, () => problem(400, 'sso_state_invalid')),
    );
    renderAt(RETURN);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '没有与此身份对应的 EnvArk 用户');
    cleanup();

    renderAt(RETURN);
    expect(await screen.findByRole('alert')).toHaveProperty(
      'textContent',
      '登录请求已过期，或不是在此浏览器发起的',
    );
    expect(screen.getByRole('button', { name: '返回登录' })).toBeTruthy();
  });

  it('returns to the page that bound the provider', async () => {
    session.start('bob');
    server.use(
      http.post(CALLBACK, () =>
        HttpResponse.json<SsoCallbackOutputBody>({
          mfa_required: false,
          mfa_methods: [],
          username: 'bob',
          redirect: '/profile',
          bound: true,
        }),
      ),
    );
    const { router } = renderAt(RETURN);
    expect(await screen.findByText('已绑定登录方式')).toBeTruthy();
    await waitFor(() => expect(pathname(router)).toBe('/profile'));
  });

  it('leads back to the personal settings when the identity belongs to someone else', async () => {
    session.start('bob');
    server.use(http.post(CALLBACK, () => problem(409, 'identity_in_use')));
    const { router, user } = renderAt(RETURN);
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '此身份已绑定到其他账号');
    await user.click(screen.getByRole('button', { name: '返回个人设置' }));
    await waitFor(() => expect(pathname(router)).toBe('/profile'));
  });

  it('says when the provider refused the login', async () => {
    const { router, user } = renderAt('/auth/oidc/callback?error=access_denied&state=x');
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', '身份提供方拒绝了登录');
    await user.click(screen.getByRole('button', { name: '返回登录' }));
    await waitFor(() => expect(pathname(router)).toBe('/login'));
  });
});

describe('two-step verification with a Passkey', () => {
  const PASSKEY = '/api/v1/auth/login/passkey';

  /** bob passes the password step; the server then wants one of these second factors. */
  async function passwordStep(...methods: LoginResult['mfa_methods']) {
    const key = stubPasskeys();
    const id = key.register();
    server.use(
      http.post('/api/v1/auth/login', () =>
        HttpResponse.json<LoginResult>({ mfa_required: true, mfa_methods: methods }),
      ),
      http.post(`${PASSKEY}/start`, () => passkeyPrompt(id)),
      http.post(PASSKEY, () => {
        session.start('bob');
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const sent = recordRequests('post', PASSKEY);
    const target = '/profile';
    const view = renderAt(`/login?redirect=${encodeURIComponent(target)}`);
    await view.user.type(await screen.findByLabelText('用户名或邮箱'), 'bob');
    await view.user.type(screen.getByLabelText('密码'), 'bobs-password');
    await view.user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(pathname(view.router)).toBe('/login/verify'));
    return { ...view, key, target, sent, answer: { credential: expect.objectContaining({ id }) } };
  }

  it('offers the methods the user has and logs in with a Passkey', async () => {
    const { router, user, key, target, sent, answer } = await passwordStep('totp', 'passkey');

    const totp = await screen.findByRole('button', { name: 'TOTP 验证码' });
    expect(totp.getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Passkey' }));
    expect(screen.queryByRole('group', { name: '6 位验证码' })).toBeNull();

    await user.click(screen.getByRole('button', { name: '使用 Passkey 验证' }));
    await waitFor(() => expect(pathname(router)).toBe(target));
    expect(key.get).toHaveBeenCalledTimes(1);
    expect(sent.map((r) => r.body)).toEqual([answer]);
  });

  it('starts with the Passkey when it is the only second factor', async () => {
    await passwordStep('passkey');
    expect(await screen.findByRole('button', { name: '使用 Passkey 验证' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'TOTP 验证码' })).toBeNull();
  });

  it('says so when the Passkey prompt is dismissed, and can try again', async () => {
    const { router, user, key, target, sent, answer } = await passwordStep('passkey');

    key.cancelNext();
    await user.click(await screen.findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'Passkey 验证已取消或超时');
    expect(pathname(router)).toBe('/login/verify');
    expect(sent).toEqual([]);

    await user.click(screen.getByRole('button', { name: '使用 Passkey 验证' }));
    await waitFor(() => expect(pathname(router)).toBe(target));
    expect(sent.map((r) => r.body)).toEqual([answer]);
  });

  it('says why the server refused the Passkey', async () => {
    const { router, user } = await passwordStep('passkey');
    server.use(
      http.post(PASSKEY, () => validationFailed({ location: 'body.credential', code: 'invalid_passkey' })),
    );
    await user.click(await screen.findByRole('button', { name: '使用 Passkey 验证' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'Passkey 未通过验证');
    expect(pathname(router)).toBe('/login/verify');
  });
});
