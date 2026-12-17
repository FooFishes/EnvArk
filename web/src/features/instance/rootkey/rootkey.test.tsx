import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ORG, renderApp } from '@/features/shell/testing';
import { markVerified } from '@/mocks/handlers';

// Downloads would navigate the test document away.
vi.mock('@/features/entry/download', () => ({ downloadText: vi.fn() }));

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
    markVerified();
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
    markVerified();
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

  it('asks to confirm identity before switching', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '切换为手动解封' }));
    const dialog = await screen.findByRole('dialog', { name: '切换为手动解封' });
    await user.type(within(dialog).getByLabelText('输入 手动解封 以确认'), '手动解封');
    await user.click(within(dialog).getByRole('button', { name: '生成分片' }));
    expect(await screen.findByRole('dialog', { name: '重新验证身份' })).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: '保存分片' })).toBeNull();
  });

  it('rotates the root key once the key is saved and the kit downloaded', async () => {
    markVerified();
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '轮换根密钥' }));
    const dialog = await screen.findByRole('alertdialog', { name: '轮换根密钥？' });
    await user.type(within(dialog).getByLabelText('输入 轮换根密钥 以确认'), '轮换根密钥');
    await user.click(within(dialog).getByRole('button', { name: '生成新根密钥' }));

    const save = await screen.findByRole('dialog', { name: '保存新根密钥' });
    expect(within(save).getByText('新根密钥')).toBeTruthy();
    expect(within(save).getByText('轮换前生成的快照，仍用原来的急救恢复卡恢复。')).toBeTruthy();
    const done = within(save).getByRole('button', { name: '完成轮换' }) as HTMLButtonElement;
    await user.click(within(save).getByRole('checkbox', { name: '我已保存新根密钥' }));
    expect(done.disabled).toBe(true);
    await user.click(within(save).getByRole('button', { name: '下载新的急救恢复卡' }));
    expect(done.disabled).toBe(false);
    await user.click(done);

    await waitFor(() => expect(screen.queryByRole('dialog', { name: '保存新根密钥' })).toBeNull());
    expect(
      await screen.findByText(
        '根密钥已轮换，部署中的 ENVARK_MASTER_KEY 仍是原来的根密钥。重启服务端前，在部署中改为新根密钥，否则服务端无法启动。',
      ),
    ).toBeTruthy();
  });

  it('keeps the root key when the rotation is closed', async () => {
    markVerified();
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '轮换根密钥' }));
    const dialog = await screen.findByRole('alertdialog', { name: '轮换根密钥？' });
    await user.type(within(dialog).getByLabelText('输入 轮换根密钥 以确认'), '轮换根密钥');
    await user.click(within(dialog).getByRole('button', { name: '生成新根密钥' }));
    const save = await screen.findByRole('dialog', { name: '保存新根密钥' });
    await user.click(within(save).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
