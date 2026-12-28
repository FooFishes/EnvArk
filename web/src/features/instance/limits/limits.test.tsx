import { screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { OrgSettingsOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const MiB = 1024 * 1024;
const PAGE = `/o/${ORG}/instance/limits`;

describe('全局上限与默认值', () => {
  it('sets the defaults organizations follow', async () => {
    const sent = recordRequests('patch', '/api/v1/instance/limits');
    const { user } = renderApp(PAGE);
    const def = (await screen.findByLabelText('单个文件大小上限的默认值')) as HTMLInputElement;
    const max = screen.getByLabelText('组织可设的最大值') as HTMLInputElement;
    expect(def.value).toBe('1');
    expect(max.value).toBe('100');

    await user.clear(def);
    await user.type(def, '4');
    await user.clear(max);
    await user.type(max, '8');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存 2 项改动')).toBeTruthy();
    expect(sent).toEqual([
      {
        method: 'PATCH',
        path: '/api/v1/instance/limits',
        body: { file_size_default: 4 * MiB, file_size_max: 8 * MiB, version: expect.any(String) },
      },
    ]);
  });

  it('refuses a default above the maximum', async () => {
    const { user } = renderApp(PAGE);
    const def = await screen.findByLabelText('单个文件大小上限的默认值');
    await user.clear(def);
    await user.type(def, '200');
    expect(screen.getByText('超出 1 KiB 至 100 MiB 的范围')).toBeTruthy();
    const max = screen.getByLabelText('组织可设的最大值');
    await user.clear(def);
    await user.type(def, '16');
    await user.clear(max);
    await user.type(max, '8');
    expect(screen.getByText('大于组织可设的最大值')).toBeTruthy();
    expect(screen.getByRole('button', { name: '保存' }).hasAttribute('disabled')).toBe(true);
  });

  it('shows an organization held to a lowered maximum', async () => {
    server.use(
      http.get('/api/v1/orgs/:org/settings', () =>
        HttpResponse.json<OrgSettingsOutputBody>({
          version: 'v1',
          file_size_limit: { value: 8 * MiB, default: MiB, max: 8 * MiB, editable: true, limited: true },
        }),
      ),
    );
    renderApp(`/o/${ORG}/settings`);
    const input = (await screen.findByLabelText('单个文件的大小上限')) as HTMLInputElement;
    await waitFor(() => expect(input.value).toBe('8'));
    expect(screen.getByText('默认 1 MiB，组织设置的值超过实例上限，按 8 MiB 生效')).toBeTruthy();
  });
});
