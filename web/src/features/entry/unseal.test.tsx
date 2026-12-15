import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderApp } from '@/features/shell/testing';
import { sealMock } from '@/mocks/rootKey';

describe('解封', () => {
  it('opens before anything else and unseals with the whole root key', async () => {
    const { key } = sealMock();
    const { user, router } = renderApp('/');
    await waitFor(() => expect(router.state.location.pathname).toBe('/unseal'));
    const field = await screen.findByLabelText('根密钥');
    expect(screen.queryByRole('button', { name: '改为输入根密钥分片' })).toBeNull();

    await user.click(screen.getByRole('button', { name: '解封' }));
    expect(await screen.findByText('根密钥不能为空')).toBeTruthy();
    await user.type(field, 'x'.repeat(44));
    await user.click(screen.getByRole('button', { name: '解封' }));
    expect(await screen.findByText('根密钥不正确')).toBeTruthy();

    await user.clear(field);
    await user.type(field, key);
    await user.click(screen.getByRole('button', { name: '解封' }));
    await waitFor(() => expect(router.state.location.pathname).not.toBe('/unseal'));
  });

  it('counts the shares entered', async () => {
    const { shares } = sealMock({ shares: 3, threshold: 2 });
    const { user, router } = renderApp('/login');
    await waitFor(() => expect(router.state.location.pathname).toBe('/unseal'));
    await user.click(await screen.findByRole('button', { name: '改为输入根密钥分片' }));
    expect(screen.getByText('已输入 0 / 2 个分片')).toBeTruthy();

    const field = screen.getByLabelText('分片');
    await user.type(field, shares[2] ?? '');
    await user.click(screen.getByRole('button', { name: '输入分片' }));
    expect(await screen.findByText('已输入 1 / 2 个分片')).toBeTruthy();
    expect((field as HTMLInputElement).value).toBe('');

    await user.type(field, shares[2] ?? '');
    await user.click(screen.getByRole('button', { name: '输入分片' }));
    expect(await screen.findByText('这个分片已经输入过')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '清除已输入的分片' }));
    expect(await screen.findByText('已输入 0 / 2 个分片')).toBeTruthy();

    for (const s of [shares[0], shares[1]]) {
      await user.clear(field);
      await user.type(field, s ?? '');
      await user.click(screen.getByRole('button', { name: '输入分片' }));
    }
    await waitFor(() => expect(router.state.location.pathname).not.toBe('/unseal'));
  });

  it('leaves an unsealed server', async () => {
    const { router } = renderApp('/unseal');
    await waitFor(() => expect(router.state.location.pathname).not.toBe('/unseal'));
  });
});
