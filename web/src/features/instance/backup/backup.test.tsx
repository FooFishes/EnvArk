import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { OrgAccessOutputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { emptyBackup, failLatestSnapshot, failPruning } from '@/mocks/backup';
import { server } from '@/test/setup';

const PAGE = `/o/${ORG}/instance/backup`;
const KEY = 'age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p';

const section = (name: string) => screen.findByRole('region', { name });

describe('备份与恢复', () => {
  it('shows the targets, the key and schedule, and the snapshots', async () => {
    renderApp(PAGE);
    const targets = await section('存储目标');
    expect(within(targets).getByText('2 个')).toBeTruthy();
    expect(within(targets).getByRole('rowheader', { name: 'minio-backup' })).toBeTruthy();
    expect(within(targets).getByText('s3://envark-backup/prod')).toBeTruthy();
    expect(within(targets).getByText('服务器本地目录')).toBeTruthy();

    const key = await section('备份公钥与计划');
    expect(within(key).getByText('不在服务端保存')).toBeTruthy();
    expect(within(key).getByText('每 24 小时')).toBeTruthy();
    expect(within(key).getByText('每个存储目标 30 份')).toBeTruthy();

    const snapshots = await section('快照记录');
    await waitFor(() => expect(within(snapshots).getAllByText('成功')).toHaveLength(6));
    expect(screen.getByRole('button', { name: '立即备份' })).toBeTruthy();
  });

  it('adds a local directory target', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '添加存储目标' }));
    const dialog = await screen.findByRole('dialog', { name: '添加存储目标' });
    await user.click(within(dialog).getByRole('radio', { name: '服务器本地目录' }));
    await user.type(within(dialog).getByLabelText('名称'), 'nas');
    await user.type(within(dialog).getByLabelText('目录'), 'backups');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('须为绝对路径')).toBeTruthy();

    await user.clear(within(dialog).getByLabelText('目录'));
    await user.type(within(dialog).getByLabelText('目录'), '/mnt/nas/envark');
    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await screen.findByText('已添加存储目标 nas')).toBeTruthy();
    const targets = await section('存储目标');
    expect(await within(targets).findByRole('rowheader', { name: 'nas' })).toBeTruthy();
    expect(within(targets).getByText('3 个')).toBeTruthy();
  });

  it('reports a failed 测试连接 and a name in use', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '添加存储目标' }));
    const dialog = await screen.findByRole('dialog', { name: '添加存储目标' });
    await user.type(within(dialog).getByLabelText('名称'), 'minio-backup');
    await user.type(within(dialog).getByLabelText('地址'), 'https://unreachable.example.com');
    await user.type(within(dialog).getByLabelText('存储桶与路径'), 'envark');
    await user.type(within(dialog).getByLabelText('Access Key ID'), 'envark');
    await user.type(within(dialog).getByLabelText('Secret Access Key'), 's3cret');

    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('无法连接存储目标')).toBeTruthy();

    // Changing a field drops the result of the earlier test.
    await user.clear(within(dialog).getByLabelText('地址'));
    await user.type(within(dialog).getByLabelText('地址'), 'https://s3.example.com');
    expect(within(dialog).queryByText('无法连接存储目标')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: '测试连接' }));
    expect(await within(dialog).findByText('连接成功，可以写入')).toBeTruthy();

    await user.click(within(dialog).getByRole('button', { name: '添加' }));
    expect(await within(dialog).findByText('名称已被占用')).toBeTruthy();
  });

  it('keeps the saved secret when changing a target', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '修改 minio-backup' }));
    const dialog = await screen.findByRole('dialog', { name: '修改存储目标' });
    expect(within(dialog).getByText('留空则保留已保存的值')).toBeTruthy();
    const bucket = within(dialog).getByLabelText('存储桶与路径');
    await user.clear(bucket);
    await user.type(bucket, 'envark-backup/staging');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存存储目标 minio-backup')).toBeTruthy();
    expect(await screen.findByText('s3://envark-backup/staging')).toBeTruthy();
  });

  it('removes a target after confirming', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '移除 local' }));
    const dialog = await screen.findByRole('alertdialog', { name: '移除存储目标 local？' });
    await user.click(within(dialog).getByRole('button', { name: '移除' }));
    expect(await screen.findByText('已移除存储目标 local')).toBeTruthy();
    const targets = await section('存储目标');
    await waitFor(() => expect(within(targets).queryByRole('rowheader', { name: 'local' })).toBeNull());
  });

  it('replaces and clears the backup public key', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '更换备份公钥' }));
    const dialog = await screen.findByRole('dialog', { name: '更换备份公钥' });
    expect(within(dialog).getByText('仍由当前公钥加密')).toBeTruthy();
    const input = within(dialog).getByLabelText('新公钥');
    await user.type(input, 'age1notakey');
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await within(dialog).findByText('不是有效的 age 公钥')).toBeTruthy();

    await user.clear(input);
    await user.type(input, KEY);
    await user.click(within(dialog).getByRole('button', { name: '更换' }));
    expect(await screen.findByText('已更换备份公钥')).toBeTruthy();
    const key = await section('备份公钥与计划');
    expect(await within(key).findByTitle(KEY)).toBeTruthy();

    await user.click(within(key).getByRole('button', { name: '清除备份公钥' }));
    const confirm = await screen.findByRole('alertdialog', { name: '清除备份公钥？' });
    await user.click(within(confirm).getByRole('button', { name: '清除' }));
    expect(await screen.findByText('已清除备份公钥')).toBeTruthy();
    await waitFor(() => expect(within(key).queryByText('不在服务端保存')).toBeNull());
    expect(within(key).getByRole('button', { name: '设置备份公钥' })).toBeTruthy();
  });

  it('changes how many snapshots each target keeps', async () => {
    const { user } = renderApp(PAGE);
    const key = await section('备份公钥与计划');
    await user.click(within(key).getByRole('button', { name: '修改保留份数' }));
    const dialog = await screen.findByRole('dialog', { name: '修改保留份数' });
    const input = within(dialog).getByLabelText('保留份数') as HTMLInputElement;
    expect(input.value).toBe('30');
    expect(within(dialog).getByText('每个存储目标 30 份')).toBeTruthy();

    // Fewer than now: the dialog says what goes after the next snapshot.
    await user.clear(input);
    await user.type(input, '7');
    expect(within(dialog).getByText('每个存储目标删除最近 7 份以外的快照')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已修改保留份数')).toBeTruthy();
    expect(await within(key).findByText('每个存储目标 7 份')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '修改保留份数' })).toBeNull());
  });

  it('accepts 1 to 1000 snapshots only', async () => {
    const { user } = renderApp(PAGE);
    const key = await section('备份公钥与计划');
    await user.click(within(key).getByRole('button', { name: '修改保留份数' }));
    const dialog = await screen.findByRole('dialog', { name: '修改保留份数' });
    const input = within(dialog).getByLabelText('保留份数');
    expect(within(dialog).getByText('1 至 1000')).toBeTruthy();
    const problem = '保留份数为 1 至 1000 的整数';
    for (const bad of ['0', '1001', '2.5', 'abc', ' ']) {
      await user.clear(input);
      await user.type(input, bad);
      await user.click(within(dialog).getByRole('button', { name: '保存' }));
      expect(await within(dialog).findByText(problem)).toBeTruthy();
      // A valid count clears the error before the next try.
      await user.clear(input);
      await user.type(input, '5');
      await waitFor(() => expect(within(dialog).queryByText(problem)).toBeNull());
    }
    await user.clear(input);
    await user.type(input, '1000');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(key).findByText('每个存储目标 1000 份')).toBeTruthy();
  });

  it('rejects a count out of range on the server too', async () => {
    renderApp(PAGE);
    const key = await section('备份公钥与计划');
    expect(within(key).getByText('每个存储目标 30 份')).toBeTruthy();
    const put = (retention: unknown) =>
      fetch(new URL(`/api/v1/orgs/${ORG}/instance/backup/retention`, location.href), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ retention }),
      }).then(async (r) => ({ status: r.status, body: await r.json() }));
    for (const bad of [0, 1001]) {
      const res = await put(bad);
      expect(res.status).toBe(422);
      expect(res.body.errors).toEqual([{ location: 'body.retention', code: 'invalid_retention' }]);
    }
    expect((await put(2.5)).status).toBe(422);
    expect((await put(12)).body).toEqual({ retention: 12, version: expect.any(String) });
  });

  it('removes older snapshots after a push, unless removing fails', async () => {
    failPruning('local');
    const { user } = renderApp(PAGE);
    const key = await section('备份公钥与计划');
    await user.click(within(key).getByRole('button', { name: '修改保留份数' }));
    const dialog = await screen.findByRole('dialog', { name: '修改保留份数' });
    const input = within(dialog).getByLabelText('保留份数');
    await user.clear(input);
    await user.type(input, '1');
    await user.click(within(dialog).getByRole('button', { name: '保存' }));
    expect(await within(key).findByText('每个存储目标 1 份')).toBeTruthy();

    await user.click(screen.getByRole('button', { name: '立即备份' }));
    const snapshots = await section('快照记录');
    // minio-backup keeps only the new snapshot; local cannot remove its older ones.
    expect(await within(snapshots).findAllByText('已清理', {}, { timeout: 5000 })).toHaveLength(3);
    expect(within(snapshots).getByText('旧快照未清理：存储目标拒绝了凭据')).toBeTruthy();
    expect(within(snapshots).getAllByText('成功')).toHaveLength(5);
  });

  it('takes a snapshot now', async () => {
    const { user } = renderApp(PAGE);
    await user.click(await screen.findByRole('button', { name: '立即备份' }));
    expect(await screen.findByText('已开始备份')).toBeTruthy();
    const snapshots = await section('快照记录');
    expect(await within(snapshots).findAllByText('进行中')).toHaveLength(2);
  });

  it('offers to add the first target when there is none', async () => {
    emptyBackup();
    renderApp(PAGE);
    expect(await screen.findByText('暂无存储目标')).toBeTruthy();
    expect(await screen.findByText('暂无快照')).toBeTruthy();
    expect((screen.getByRole('button', { name: '立即备份' }) as HTMLButtonElement).disabled).toBe(true);
    const key = await section('备份公钥与计划');
    expect(within(key).getAllByText('—')).toHaveLength(2);
  });

  it('is read-only with view access', async () => {
    server.use(
      http.get('/api/v1/orgs/:org', () =>
        HttpResponse.json<OrgAccessOutputBody>({
          slug: ORG,
          name: 'Acme',
          permissions: { 'instance.backup': 'view' },
        }),
      ),
    );
    renderApp(PAGE);
    expect(await screen.findByText('只读')).toBeTruthy();
    expect(await screen.findByRole('rowheader', { name: 'minio-backup' })).toBeTruthy();
    expect(await screen.findByText('每个存储目标 30 份')).toBeTruthy();
    for (const name of [
      '立即备份',
      '添加存储目标',
      '修改 minio-backup',
      '更换备份公钥',
      '清除备份公钥',
      '修改保留份数',
    ])
      expect(screen.queryByRole('button', { name })).toBeNull();
  });

  it('warns every page when the latest snapshot failed', async () => {
    failLatestSnapshot('minio-backup', 'target_unreachable');
    renderApp(`/o/${ORG}/projects`);
    const notice = await screen.findByText(/推送到 minio-backup 失败，无法连接存储目标/);
    expect(notice.closest('[role="alert"]')?.textContent).toContain('最近一次快照失败');
  });

  it('keeps the failure notice from those who cannot see backups', async () => {
    failLatestSnapshot();
    renderApp(`/o/${ORG}/projects`, 'bob');
    expect(await screen.findByRole('navigation', { name: '菜单' })).toBeTruthy();
    expect(screen.queryByText(/最近一次快照失败/)).toBeNull();
  });
});
