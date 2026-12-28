import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { LoginSettingsOutputBody, UpdateLoginSettingsInputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const LOGIN = '/api/v1/instance/login';

const defaults: LoginSettingsOutputBody = {
  password: true,
  sso: true,
  passkey: true,
  email_link: false,
  allowed_domains: [],
  version: 'v1',
};

/** Serves the login settings, which every accepted change moves to the next version. */
function serveSettings(over: Partial<LoginSettingsOutputBody> = {}) {
  let current = { ...defaults, ...over };
  let n = 1;
  server.use(
    http.get(LOGIN, () => HttpResponse.json<LoginSettingsOutputBody>(current)),
    http.put<never, UpdateLoginSettingsInputBody>(LOGIN, async ({ request }) => {
      n += 1;
      current = { ...current, ...(await request.json()), version: `v${n}` };
      return HttpResponse.json<LoginSettingsOutputBody>(current);
    }),
  );
}

const open = () => renderApp(`/o/${ORG}/instance/login`);
const toggle = (name: string) => screen.findByRole('switch', { name }, { timeout: 3000 });
const { version: _, ...body } = defaults;

describe('登录与注册', () => {
  it('turns a login method off once the identity is confirmed', async () => {
    serveSettings();
    server.use(
      http.put(LOGIN, () => problem(403, 'reauth_required'), { once: true }),
      http.post('/api/v1/auth/reauth', () => new HttpResponse(null, { status: 204 })),
    );
    const sent = recordRequests('put', LOGIN);
    const { user } = open();
    const password = await toggle('密码');
    expect(screen.queryByText('实例管理员仍可使用密码登录')).toBeNull();
    await user.click(password);
    const reauth = await screen.findByRole('dialog', { name: '重新验证身份' });
    await user.type(within(reauth).getByLabelText('密码'), 'envark-demo');
    await user.click(within(reauth).getByRole('button', { name: '验证' }));
    expect(await screen.findByText('已停用密码登录')).toBeTruthy();
    await waitFor(() => expect(password.getAttribute('aria-checked')).toBe('false'));
    expect(screen.getByText('实例管理员仍可使用密码登录')).toBeTruthy();
    const change = { ...body, password: false, version: 'v1' };
    expect(sent.map((r) => r.body)).toEqual([change, change]);
  });

  it('says why a change is refused, and keeps the setting', async () => {
    serveSettings({ password: false, sso: false });
    server.use(http.put(LOGIN, () => problem(409, 'login_method_required')));
    const { user } = open();
    const passkey = await toggle('Passkey');
    await user.click(passkey);
    expect(await screen.findByText('至少允许一种登录方式')).toBeTruthy();
    expect(passkey.getAttribute('aria-checked')).toBe('true');
  });

  it('offers mailed links only with a mail server', async () => {
    serveSettings({ missing: 'mail_not_configured' });
    open();
    expect((await toggle('邮件链接')).getAttribute('aria-disabled')).toBe('true');
    expect(screen.getAllByText(/需要先配置邮件发信/).length).toBeGreaterThan(0);
  });

  it('keeps the list of domains whose users get an account', async () => {
    serveSettings();
    const sent = recordRequests('put', LOGIN);
    const { user } = open();
    const field = await screen.findByLabelText('自动创建账号的邮箱域名', undefined, { timeout: 3000 });
    await user.type(field, 'example{Enter}');
    expect(await screen.findByText('域名格式不正确')).toBeTruthy();
    expect(sent).toEqual([]);
    await user.clear(field);
    await user.type(field, '@Acme.example{Enter}');
    await user.click(await screen.findByRole('button', { name: '移除 acme.example' }));
    await waitFor(() => expect(screen.queryByText('acme.example')).toBeNull());
    expect(sent.map((r) => r.body)).toEqual([
      { ...body, allowed_domains: ['acme.example'], version: 'v1' },
      { ...body, allowed_domains: [], version: 'v2' },
    ]);
  });
});
