import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderApp } from '@/features/shell/testing';
import { addCliRequest, cliState } from '@/mocks/cli';
import { db } from '@/mocks/handlers';
import { normalizeCode } from './code';

const request = (code: string) => cliState().requests.find((r) => r.userCode === code);

describe('命令行登录确认页', () => {
  it('allows the device', async () => {
    const { user } = renderApp('/cli/confirm?code=WDJB-MJHT');
    expect(await screen.findByRole('heading', { name: '允许此设备登录？' })).toBeTruthy();
    expect(screen.getByText('alice-macbook')).toBeTruthy();
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
    expect(screen.getByText('允许后，该设备上的 envark 以 alice 的身份读取密钥')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByRole('heading', { name: '已允许' })).toBeTruthy();
    expect(request('WDJB-MJHT')?.decision).toMatchObject({ allowed: true });
    expect(cliState().logins.some((l) => l.deviceName === 'alice-macbook')).toBe(true);
    expect(db.audit[0]).toMatchObject({ action: 'cli.login', resource: 'alice-macbook' });
  });

  it('denies the device', async () => {
    const { user } = renderApp('/cli/confirm?code=wdjbmjht');
    await user.click(await screen.findByRole('button', { name: '拒绝' }));
    expect(await screen.findByRole('heading', { name: '已拒绝' })).toBeTruthy();
    expect(request('WDJB-MJHT')?.decision).toMatchObject({ allowed: false });
    expect(cliState().logins.some((l) => l.deviceName === 'alice-macbook')).toBe(false);
    expect(db.audit[0]).toMatchObject({ action: 'cli.login_denied', result: 'denied' });
  });

  it('shows an expired code', async () => {
    renderApp('/cli/confirm?code=BCDF-GHJK');
    expect(await screen.findByRole('heading', { name: '短码已过期' })).toBeTruthy();
    expect(screen.getByText('在终端重新执行 envark login')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '允许' })).toBeNull();
  });

  it('reloads when the code ran out before 允许', async () => {
    addCliRequest('ZZZZ-ZZZZ', 'ci-runner');
    const { user } = renderApp('/cli/confirm?code=ZZZZ-ZZZZ');
    await screen.findByRole('heading', { name: '允许此设备登录？' });
    const r = request('ZZZZ-ZZZZ');
    if (r) r.expiresAt = Date.now() - 1;
    await user.click(screen.getByRole('button', { name: '允许' }));
    expect(await screen.findByRole('heading', { name: '短码已过期' })).toBeTruthy();
    expect(cliState().logins.some((l) => l.deviceName === 'ci-runner')).toBe(false);
  });

  it('asks for the code when the link has none, and rejects a wrong one', async () => {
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
    const { user, router } = renderApp('/cli/confirm?code=WDJB-MJHT');
    localStorage.removeItem('envark.mock.session');
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'));
    expect(router.state.location.search).toMatchObject({ redirect: '/cli/confirm?code=WDJB-MJHT' });

    await user.type(await screen.findByLabelText('账号'), 'alice');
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
