import { screen, waitFor } from '@testing-library/react';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { UpdateOrgSettingsInputBody } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests, type SentRequest, validationFailed } from '@/test/requests';
import { server } from '@/test/setup';

const MiB = 1024 * 1024;
const ENDPOINT = '/api/v1/orgs/:org/settings';

/** The request that saves the given changes, with the version the page loaded. */
const patch = (changes: UpdateOrgSettingsInputBody): SentRequest => ({
  method: 'PATCH',
  path: `/api/v1/orgs/${ORG}/settings`,
  body: { ...changes, version: expect.any(String) },
});

describe('organization settings', () => {
  it('saves the file size limit and restores the default', async () => {
    const sent = recordRequests('patch', ENDPOINT);
    const { user } = renderApp(`/o/${ORG}/settings`);
    const input = (await screen.findByLabelText('单个文件的大小上限')) as HTMLInputElement;
    expect(input.value).toBe('1');
    expect(screen.getByText('默认 1 MiB')).toBeTruthy();
    expect(screen.getByRole('heading', { name: '密钥' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: '证书' })).toBeTruthy();

    // Discarding and saving show up with the first change, and leave once it is saved.
    const [reset] = screen.getAllByRole('button', { name: '恢复默认' }) as [HTMLElement];
    expect(screen.queryByRole('button', { name: '保存' })).toBeNull();
    expect(reset.hasAttribute('disabled')).toBe(true);

    await user.clear(input);
    await user.type(input, '4');
    expect(screen.getByText('项未保存的改动', { exact: false })).toBeTruthy();
    const save = screen.getByRole('button', { name: '保存' });
    expect(save.hasAttribute('disabled')).toBe(false);
    await user.click(save);
    expect(await screen.findByText('已保存 1 项改动')).toBeTruthy();
    expect(sent).toEqual([patch({ file_size_limit: 4 * MiB })]);
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存' })).toBeNull());

    await user.click(reset);
    expect(input.value).toBe('1');
    expect(reset.hasAttribute('disabled')).toBe(true);
    await user.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存' })).toBeNull());
    expect(sent.slice(1)).toEqual([patch({ reset: ['file_size_limit'] })]);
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

  it('takes reminder points of 1 to 365 days', async () => {
    const sent = recordRequests('patch', ENDPOINT);
    const { user } = renderApp(`/o/${ORG}/settings`);
    await user.click(await screen.findByLabelText('证书到期提醒的时间点'));
    const day = screen.getByLabelText('提前天数');
    await user.type(day, '400{Enter}');
    expect(screen.getByText('仅限 1 至 365 的整数')).toBeTruthy();
    await user.clear(day);
    await user.type(day, '365{Enter}');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('已保存 1 项改动')).toBeTruthy();
    expect(sent).toEqual([patch({ expiry_reminders: [365, 30, 14, 7, 1] })]);
  });

  it('shows the server refusing one reminder point under the field', async () => {
    server.use(
      http.patch(ENDPOINT, () =>
        validationFailed({ location: 'body.expiry_reminders[0]', code: 'out_of_range' }),
      ),
    );
    const { user } = renderApp(`/o/${ORG}/settings`);
    await user.click(await screen.findByLabelText('证书到期提醒的时间点'));
    await user.type(screen.getByLabelText('提前天数'), '60{Enter}');
    await user.click(screen.getByRole('button', { name: '保存' }));
    expect(await screen.findByText('仅限 1 至 365 的整数')).toBeTruthy();
    expect(screen.queryByRole('alert')).toBeNull();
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
    const sent = recordRequests('patch', ENDPOINT);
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

    expect(sent).toEqual([
      patch({ expiry_webhooks: [{ url: 'ftp://10.0.0.5/bot' }] }),
      patch({ expiry_webhooks: [{ url: 'http://10.0.0.5:8080/bot', secret: 's3cret' }] }),
    ]);
    await waitFor(() =>
      expect((screen.getByLabelText('Webhook 1 签名密钥') as HTMLInputElement).placeholder).toBe(
        '已设置，留空保持不变',
      ),
    );
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存' })).toBeNull());
  });
});
