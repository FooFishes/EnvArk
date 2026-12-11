import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { cliState } from '@/mocks/cli';
import { db } from '@/mocks/handlers';

const section = async () => screen.findByRole('region', { name: '命令行登录' });

describe('个人设置的命令行登录', () => {
  it('lists the devices and revokes one', async () => {
    const { user } = renderApp(`/o/${ORG}/profile`);
    const devices = await section();
    const row = (await within(devices).findByText('build-box')).closest('tr') as HTMLElement;
    expect(within(devices).getByText('alice-thinkpad')).toBeTruthy();
    expect(within(devices).getByText('5 分钟前')).toBeTruthy();
    expect(within(row).getByText('2 天前')).toBeTruthy();

    await user.click(within(row).getByRole('button', { name: '吊销' }));
    const dialog = await screen.findByRole('alertdialog', { name: '吊销 build-box 的命令行登录？' });
    await user.click(within(dialog).getByRole('button', { name: '吊销' }));
    expect(await screen.findByText('已吊销命令行登录')).toBeTruthy();
    await waitFor(() => expect(within(devices).queryByText('build-box')).toBeNull());
    expect(within(devices).getByText('alice-thinkpad')).toBeTruthy();
    expect(cliState().logins.map((l) => l.deviceName)).toEqual(['alice-thinkpad']);
    expect(db.audit[0]).toMatchObject({ action: 'cli.revoke', resource: 'build-box' });
  });

  it('shows — when no device is logged in', async () => {
    renderApp(`/o/${ORG}/profile`, 'bob');
    const devices = await section();
    expect(await within(devices).findByText('—')).toBeTruthy();
    expect(within(devices).queryByRole('button', { name: '吊销' })).toBeNull();
  });

  it('ends every login when the password changes', async () => {
    const alice = db.users.find((u) => u.username === 'alice');
    if (alice) alice.password = 'another-password';
    renderApp(`/o/${ORG}/profile`);
    const devices = await section();
    expect(await within(devices).findByText('—')).toBeTruthy();
    expect(within(devices).queryByText('alice-thinkpad')).toBeNull();
  });
});
