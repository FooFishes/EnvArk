import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const MiB = 1024 * 1024;

describe('organization settings', () => {
  it('saves the file size limit and restores the default', async () => {
    const { user } = renderApp(`/o/${ORG}/settings`);
    const input = (await screen.findByLabelText('单个文件的大小上限')) as HTMLInputElement;
    expect(input.value).toBe('1');
    expect(screen.getByText('默认 1 MiB')).toBeTruthy();
    expect(screen.getByRole('heading', { name: '密钥' })).toBeTruthy();
    // Certificates are not delivered by this server, so their group stays hidden.
    expect(screen.queryByRole('heading', { name: '证书' })).toBeNull();

    const save = screen.getByRole('button', { name: '保存' });
    const reset = screen.getByRole('button', { name: '恢复默认' });
    expect(save.hasAttribute('disabled')).toBe(true);
    expect(reset.hasAttribute('disabled')).toBe(true);

    await user.clear(input);
    await user.type(input, '4');
    expect(save.hasAttribute('disabled')).toBe(false);
    await user.click(save);
    expect(await screen.findByText('已保存 1 项改动')).toBeTruthy();
    const { db } = await import('@/mocks/handlers');
    expect(db.org.fileSizeLimit).toBe(4 * MiB);
    await waitFor(() => expect(save.hasAttribute('disabled')).toBe(true));

    await user.click(reset);
    expect(input.value).toBe('1');
    expect(reset.hasAttribute('disabled')).toBe(true);
    await user.click(save);
    await waitFor(() => expect(db.org.fileSizeLimit).toBeNull());
    expect(input.value).toBe('1');
  });

  it('rejects values outside the accepted range', async () => {
    const { user } = renderApp(`/o/${ORG}/settings`);
    const input = await screen.findByLabelText('单个文件的大小上限');
    await user.clear(input);
    await user.type(input, '200');
    expect(screen.getByText('超出 1 KiB 至 100 MiB 的范围')).toBeTruthy();
    expect(screen.getByRole('button', { name: '保存' }).hasAttribute('disabled')).toBe(true);
    await user.clear(input);
    await user.type(input, 'abc');
    expect(screen.getByText('仅限数字')).toBeTruthy();
  });

  it('is read-only for auditors', async () => {
    renderApp(`/o/${ORG}/settings`, 'carol');
    const input = (await screen.findByLabelText('单个文件的大小上限')) as HTMLInputElement;
    expect(input.disabled).toBe(true);
    expect(screen.getByText('只读')).toBeTruthy();
    expect(screen.queryByRole('button', { name: '保存' })).toBeNull();
    expect(screen.queryByRole('button', { name: '恢复默认' })).toBeNull();
  });
});
