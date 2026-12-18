import { screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { renderApp } from '@/features/shell/testing';
import { sealMock } from '@/mocks/rootKey';

/** Signs in to the unseal page as the instance administrator. */
async function signIn(user: ReturnType<typeof renderApp>['user']) {
  await user.type(await screen.findByLabelText('账号'), 'alice');
  await user.type(screen.getByLabelText('密码'), 'envark-demo');
  await user.click(screen.getByRole('button', { name: '登录' }));
}

describe('解封', () => {
  it('opens before anything else and unseals with the whole root key', async () => {
    const { key } = sealMock();
    const { user, router } = renderApp('/');
    await waitFor(() => expect(router.state.location.pathname).toBe('/unseal'));
    await signIn(user);
    await screen.findByLabelText('根密钥');
    // Shares handed out before switching to a whole root key still unseal.
    await user.click(screen.getByRole('button', { name: '改为输入根密钥分片' }));
    expect(await screen.findByLabelText('分片')).toBeTruthy();
    expect(screen.queryByText(/已输入 \d+ \/ \d+ 个分片/)).toBeNull();
    await user.click(screen.getByRole('button', { name: '改为输入完整根密钥' }));
    const field = await screen.findByLabelText('根密钥');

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
    await signIn(user);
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
  }, 15_000);

  it('asks an instance administrator to sign in first', async () => {
    sealMock();
    const { user } = renderApp('/unseal');
    await user.type(await screen.findByLabelText('账号'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'wrong-password');
    await user.click(screen.getByRole('button', { name: '登录' }));
    expect(await screen.findByText('账号或密码不正确，或账号不是实例管理员')).toBeTruthy();
    expect(screen.queryByLabelText('根密钥')).toBeNull();
  });

  it('leaves an unsealed server', async () => {
    const { router } = renderApp('/unseal');
    await waitFor(() => expect(router.state.location.pathname).not.toBe('/unseal'));
  });
});
