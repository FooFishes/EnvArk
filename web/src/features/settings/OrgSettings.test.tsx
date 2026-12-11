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
    expect(screen.getByRole('heading', { name: '证书' })).toBeTruthy();

    const save = screen.getByRole('button', { name: '保存' });
    const [reset] = screen.getAllByRole('button', { name: '恢复默认' }) as [HTMLElement];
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
    expect(screen.getAllByText('只读').length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: '保存' })).toBeNull();
    expect(screen.queryByRole('button', { name: '恢复默认' })).toBeNull();
    expect(screen.queryByRole('button', { name: '添加 Webhook' })).toBeNull();
  });

  it('adds, tests and saves expiry webhooks', async () => {
    const { user } = renderApp(`/o/${ORG}/settings`);
    await user.click(await screen.findByRole('button', { name: '添加 Webhook' }));
    const url = screen.getByLabelText('Webhook 1 地址');

    await user.type(url, 'http://10.0.0.5:8080/fail');
    await user.click(screen.getByRole('button', { name: '发送测试' }));
    expect(await screen.findByText('发送失败：webhook answered 502: bot is down')).toBeTruthy();

    await user.clear(url);
    await user.type(url, 'ftp://10.0.0.5/bot');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('仅限 http 或 https 地址')).toBeTruthy();

    await user.clear(url);
    await user.type(url, 'http://10.0.0.5:8080/bot');
    await user.type(screen.getByLabelText('Webhook 1 签名密钥'), 's3cret');
    await user.click(screen.getByRole('button', { name: '发送测试' }));
    expect(await screen.findByText('已发送测试事件')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存 1 项改动')).toBeTruthy();

    const { certsState } = await import('@/mocks/certsDb');
    expect(certsState().webhooks).toMatchObject([{ url: 'http://10.0.0.5:8080/bot', secret: 's3cret' }]);
    await waitFor(() =>
      expect((screen.getByLabelText('Webhook 1 签名密钥') as HTMLInputElement).placeholder).toBe(
        '已设置，留空保持不变',
      ),
    );
    expect(screen.getByRole('button', { name: '保存' }).hasAttribute('disabled')).toBe(true);
  });
});
