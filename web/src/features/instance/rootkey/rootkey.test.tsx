import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';

const PAGE = `/o/${ORG}/instance/root-key`;

describe('根密钥', () => {
  it('shows how the root key is kept, never the key', async () => {
    renderApp(PAGE);
    expect(await screen.findByText('环境变量 ENVARK_MASTER_KEY')).toBeTruthy();
    expect(screen.getByText('自动')).toBeTruthy();
    expect(screen.queryByText('SHA256:9c41 7ad2 03fe 6b18')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('switches to shares once they are saved', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '切换为手动解封' }));
    const dialog = await screen.findByRole('dialog', { name: '切换为手动解封' });
    const make = within(dialog).getByRole('button', { name: '生成分片' }) as HTMLButtonElement;
    expect(make.disabled).toBe(true);

    await user.clear(within(dialog).getByLabelText('解封所需分片'));
    await user.type(within(dialog).getByLabelText('解封所需分片'), '6');
    expect(within(dialog).getByText('解封所需分片为 2 到 5')).toBeTruthy();
    await user.clear(within(dialog).getByLabelText('解封所需分片'));
    await user.type(within(dialog).getByLabelText('解封所需分片'), '3');
    await user.type(within(dialog).getByLabelText('输入 手动解封 以确认'), '手动解封');
    await user.click(make);

    const save = await screen.findByRole('dialog', { name: '保存分片' });
    expect(within(save).getAllByText(/^分片 \d$/)).toHaveLength(5);
    expect(within(save).getAllByRole('img', { name: '已隐藏' })).toHaveLength(5);
    const done = within(save).getByRole('button', { name: '完成切换' }) as HTMLButtonElement;
    expect(done.disabled).toBe(true);
    await user.click(within(save).getByRole('checkbox', { name: '我已保存全部分片' }));
    await user.click(done);

    expect(await screen.findByText('分片，共 5 片，任意 3 片可以解封')).toBeTruthy();
    expect(screen.getByText('手动解封')).toBeTruthy();
    expect(
      screen.getByText('重启服务端前，从部署中删除 ENVARK_MASTER_KEY，否则服务端无法启动。'),
    ).toBeTruthy();
    expect(screen.getByRole('button', { name: '切换为自动保管' })).toBeTruthy();
  });

  it('keeps the custody when the shares are not saved', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '切换为手动解封' }));
    const dialog = await screen.findByRole('dialog', { name: '切换为手动解封' });
    await user.click(within(dialog).getByRole('button', { name: '完整根密钥' }));
    await user.type(within(dialog).getByLabelText('输入 手动解封 以确认'), '手动解封');
    await user.click(within(dialog).getByRole('button', { name: '显示根密钥' }));
    const save = await screen.findByRole('dialog', { name: '保存根密钥' });
    await user.click(within(save).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText('自动')).toBeTruthy();
    expect(screen.getByRole('button', { name: '切换为手动解封' })).toBeTruthy();
  });
});
