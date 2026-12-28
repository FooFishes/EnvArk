import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { CliLoginRequest } from '@/api/gen/types.gen';
import { renderApp } from '@/features/shell/testing';
import { problem, recordRequests } from '@/test/requests';
import { session } from '@/test/session';
import { server } from '@/test/setup';
import { normalizeCode } from './code';

const REQUEST = '/api/v1/auth/cli/requests/:code';

/** One device waits with the code WDJB-MJHT, which the server reads in any notation; no other code is known. */
function serveRequest(initial: CliLoginRequest['status'] = 'pending') {
  let status = initial;
  const view = () =>
    HttpResponse.json<CliLoginRequest>({
      user_code: 'WDJB-MJHT',
      device_name: 'laptop',
      created_at: '2026-12-01T00:00:00Z',
      expires_at: '2026-12-01T00:10:00Z',
      status,
    });
  const answer = (next: CliLoginRequest['status']) => () => {
    if (status === 'expired') return problem(410, 'cli_code_expired');
    status = next;
    return view();
  };
  server.use(
    http.get(REQUEST, ({ params }) =>
      normalizeCode(String(params.code)) === 'WDJB-MJHT' ? view() : problem(404, 'cli_code_invalid'),
    ),
    http.post(`${REQUEST}/allow`, answer('allowed')),
    http.post(`${REQUEST}/deny`, answer('denied')),
  );
  return {
    allowed: recordRequests('post', `${REQUEST}/allow`),
    denied: recordRequests('post', `${REQUEST}/deny`),
    expire: () => {
      status = 'expired';
    },
  };
}

describe('命令行登录确认页', () => {
  it('allows the device', async () => {
    const { allowed, denied } = serveRequest();
    const { user } = renderApp('/cli/confirm?code=WDJB-MJHT');
    expect(await screen.findByRole('heading', { name: '允许此设备登录？' })).toBeTruthy();
    expect(screen.getByText('laptop')).toBeTruthy();
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
    expect(screen.getByText('允许后，该设备上的 envark 以 alice 的身份读取密钥')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByRole('heading', { name: '已允许' })).toBeTruthy();
    expect(allowed).toEqual([
      { method: 'POST', path: '/api/v1/auth/cli/requests/WDJB-MJHT/allow', body: undefined },
    ]);
    expect(denied).toEqual([]);
  });

  it('denies the device', async () => {
    const { allowed, denied } = serveRequest();
    const { user } = renderApp('/cli/confirm?code=wdjbmjht');
    await user.click(await screen.findByRole('button', { name: '拒绝' }));
    expect(await screen.findByRole('heading', { name: '已拒绝' })).toBeTruthy();
    expect(denied).toEqual([
      { method: 'POST', path: '/api/v1/auth/cli/requests/wdjbmjht/deny', body: undefined },
    ]);
    expect(allowed).toEqual([]);
  });

  it('shows an expired code', async () => {
    serveRequest('expired');
    renderApp('/cli/confirm?code=WDJB-MJHT');
    expect(await screen.findByRole('heading', { name: '短码已过期' })).toBeTruthy();
    expect(screen.getByText('在终端重新执行 envark login')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '允许' })).toBeNull();
  });

  it('reloads when the code ran out before 允许', async () => {
    const { allowed, expire } = serveRequest();
    const { user } = renderApp('/cli/confirm?code=WDJB-MJHT');
    await screen.findByRole('heading', { name: '允许此设备登录？' });
    expire();
    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByRole('heading', { name: '短码已过期' })).toBeTruthy();
    expect(allowed).toHaveLength(1);
  });

  it('asks for the code when the link has none, and rejects a wrong one', async () => {
    serveRequest();
    const { user, router } = renderApp('/cli/confirm');
    const input = await screen.findByLabelText('短码');
    await user.type(input, 'abc');
    await user.click(screen.getByRole('button', { name: '继续' }));
    expect(await screen.findByText('短码为 8 位字母')).toBeTruthy();

    await user.clear(input);
    await user.type(input, 'bbbb cccc');
    await user.click(screen.getByRole('button', { name: '继续' }));
    expect(await screen.findByText('短码不正确，或没有设备在等待此短码')).toBeTruthy();
    expect(router.state.location.search).toMatchObject({ code: 'BBBB-CCCC' });

    await user.clear(screen.getByLabelText('短码'));
    await user.type(screen.getByLabelText('短码'), 'wdjb-mjht');
    await user.click(screen.getByRole('button', { name: '继续' }));
    expect(await screen.findByRole('heading', { name: '允许此设备登录？' })).toBeTruthy();
  });

  it('sends a logged-out user through login and back', async () => {
    serveRequest();
    const { user, router } = renderApp('/cli/confirm?code=WDJB-MJHT');
    session.end();
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: '/cli/confirm?code=WDJB-MJHT' });

    await user.type(await screen.findByLabelText('用户名或邮箱'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'envark-demo');
    await user.click(screen.getByRole('button', { name: '登录' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/cli/confirm'));
    expect(await screen.findByRole('heading', { name: '允许此设备登录？' })).toBeTruthy();
  });
});

describe('normalizeCode', () => {
  it('accepts any case, spaces and hyphens', () => {
    expect(normalizeCode('wdjb-mjht')).toBe('WDJB-MJHT');
    expect(normalizeCode(' WDJB MJHT ')).toBe('WDJB-MJHT');
    expect(normalizeCode('WDJBMJHT')).toBe('WDJB-MJHT');
  });

  it('rejects vowels, digits and wrong lengths', () => {
    expect(normalizeCode('WDJB-MJHA')).toBeUndefined();
    expect(normalizeCode('WDJB-MJH1')).toBeUndefined();
    expect(normalizeCode('WDJB-MJH')).toBeUndefined();
  });
});
