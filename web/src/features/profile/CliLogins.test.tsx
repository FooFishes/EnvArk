import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { CliDevice, CliLoginsOutputBody } from '@/api/gen/types.gen';
import { renderApp } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const LOGINS = '/api/v1/me/cli-logins';
const MINUTE = 60_000;
const DAY = 24 * 60 * MINUTE;

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const section = async () => screen.findByRole('region', { name: '命令行登录' });

/** Serves the devices; revoking one takes it off the list. */
function serveLogins(...devices: CliDevice[]) {
  let logins = devices;
  server.use(
    http.get(LOGINS, () => HttpResponse.json<CliLoginsOutputBody>({ logins })),
    http.delete(`${LOGINS}/:id`, ({ params }) => {
      logins = logins.filter((d) => d.id !== params.id);
      return new HttpResponse(null, { status: 204 });
    }),
  );
}

describe('个人设置的命令行登录', () => {
  it('lists the devices and revokes one', async () => {
    serveLogins(
      { id: 'laptop-id', name: 'laptop', created_at: ago(30 * DAY), last_used_at: ago(5 * MINUTE) },
      { id: 'build-box-id', name: 'build-box', created_at: ago(9 * DAY), last_used_at: ago(2 * DAY) },
    );
    const sent = recordRequests('delete', `${LOGINS}/:id`);
    const { user } = renderApp('/profile');
    const devices = await section();
    const row = (await within(devices).findByText('build-box')).closest('li') as HTMLElement;
    expect(within(devices).getByText('laptop')).toBeTruthy();
    expect(within(devices).getByText('5 分钟前')).toBeTruthy();
    expect(within(row).getByText('2 天前')).toBeTruthy();

    await user.click(within(row).getByRole('button', { name: '吊销' }));
    const dialog = await screen.findByRole('alertdialog', { name: '吊销 build-box 的命令行登录？' });
    expect(sent).toEqual([]);
    await user.click(within(dialog).getByRole('button', { name: '吊销' }));
    expect(await screen.findByText('已吊销命令行登录')).toBeTruthy();
    await waitFor(() => expect(within(devices).queryByText('build-box')).toBeNull());
    expect(within(devices).getByText('laptop')).toBeTruthy();
    expect(sent).toEqual([{ method: 'DELETE', path: `${LOGINS}/build-box-id`, body: undefined }]);
  });

  it('shows — when no device is logged in', async () => {
    serveLogins();
    renderApp('/profile');
    const devices = await section();
    expect(await within(devices).findByText('—')).toBeTruthy();
    expect(within(devices).queryByRole('button', { name: '吊销' })).toBeNull();
  });
});
