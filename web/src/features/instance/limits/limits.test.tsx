import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { db } from '@/mocks/handlers';

const MiB = 1024 * 1024;
const PAGE = `/o/${ORG}/instance/limits`;

describe('全局上限与默认值', () => {
  it('sets the defaults organizations follow', async () => {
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
    expect(db.limits.fileDefault).toBe(4 * MiB);
    expect(db.limits.fileMax).toBe(8 * MiB);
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
    db.org.fileSizeLimit = 50 * MiB;
    db.limits.fileMax = 8 * MiB;
    renderApp(`/o/${ORG}/settings`);
    const input = (await screen.findByLabelText('单个文件的大小上限')) as HTMLInputElement;
    await waitFor(() => expect(input.value).toBe('8'));
    expect(screen.getByText('默认 1 MiB，组织设置的值超过实例上限，按 8 MiB 生效')).toBeTruthy();
  });
});
