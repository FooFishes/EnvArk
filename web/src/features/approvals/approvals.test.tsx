import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { getApprovalRequestQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { ApprovalRequestDetail } from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { recordRequests } from '@/test/requests';
import { server } from '@/test/setup';

const PAGE = `/o/${ORG}/approvals`;
const REQUEST = '/api/v1/orgs/:org/approval-requests/:number';
const sentTo = (n: number, action: string) => `/api/v1/orgs/${ORG}/approval-requests/${n}/${action}`;

const tab = (name: string) => screen.findByRole('region', { name });
const numbers = (region: HTMLElement) =>
  within(region)
    .queryAllByRole('rowheader')
    .map((r) => r.textContent);
const request = (n: number) => screen.findByRole('region', { name: `请求 #${n}` });

describe('approvals', () => {
  it('counts waiting requests in the menu and lists them', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await screen.findByRole('link', { name: /^审批\s*，2 条待审批$/ }, { timeout: 4000 }));
    const region = await tab('待审批');
    await waitFor(() => expect(numbers(region)).toEqual(['#4', '#3']));
    expect(within(region).getByText('payment-api/android-release')).toBeTruthy();
    expect(within(region).getByText('接入 Apple Pay')).toBeTruthy();
    const tabs = screen.getByRole('navigation', { name: '审批' });
    expect(
      within(tabs)
        .getAllByRole('link')
        .map((l) => l.textContent),
    ).toEqual(['待审批（2）', '我提交的', '已处理', '审批保护']);
  });

  it('shows the values on request, then applies the change on approval', async () => {
    const approved = recordRequests('post', `${REQUEST}/approve`);
    const { user } = renderApp(`${PAGE}/3`);
    const page = await request(3);
    expect(within(page).getByText('/APPLE_PAY_MERCHANT_ID')).toBeTruthy();
    expect(within(page).queryByText('merchant.com.acme.pay')).toBeNull();
    await user.click(within(page).getByRole('button', { name: '显示值' }));
    expect(await within(page).findByText('merchant.com.acme.pay')).toBeTruthy();
    expect(within(page).getByText('rotated-2026-12')).toBeTruthy();

    await user.click(within(page).getByRole('button', { name: '批准' }));
    const dialog = await screen.findByRole('alertdialog', { name: '批准请求 #3？' });
    expect(within(dialog).getByText('批准后改动以提交人的身份立即生效。')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '批准' }));
    expect(await screen.findByText('已批准 #3')).toBeTruthy();
    expect(within(page).getByText('已批准')).toBeTruthy();
    expect(within(page).getByText(/由 alice 批准/)).toBeTruthy();
    expect(within(page).queryByRole('button', { name: '批准' })).toBeNull();
    expect(approved).toEqual([{ method: 'POST', path: sentTo(3, 'approve'), body: undefined }]);
  });

  it('marks the request failed when the key changed after it was submitted', async () => {
    const { user, queryClient } = renderApp(`${PAGE}/3`);
    const page = await request(3);
    // Someone else saved the key the request updates: approving it cannot apply the change.
    const loaded = queryClient.getQueryData<ApprovalRequestDetail>(
      getApprovalRequestQueryKey({ path: { org: ORG, number: 3 } }),
    );
    if (!loaded) throw new Error('no request');
    let current = loaded;
    server.use(
      http.get(REQUEST, () => HttpResponse.json<ApprovalRequestDetail>(current)),
      http.post(`${REQUEST}/approve`, () => {
        current = {
          ...loaded,
          status: 'failed',
          can: { ...loaded.can, approve: false, reject: false, withdraw: false },
          decision: { by: 'alice', at: '2026-12-01T00:00:00Z', self_approved: false, failure: 'stale' },
        };
        return HttpResponse.json<ApprovalRequestDetail>(current);
      }),
    );
    await user.click(within(page).getByRole('button', { name: '批准' }));
    const dialog = await screen.findByRole('alertdialog', { name: '批准请求 #3？' });
    await user.click(within(dialog).getByRole('button', { name: '批准' }));
    expect(await screen.findByText('#3 无法执行：密钥在提交后被改动')).toBeTruthy();
    expect(within(page).getByText('已失效')).toBeTruthy();
    expect(within(page).getByText('由 alice 批准，但无法执行：密钥在提交后被改动')).toBeTruthy();
    expect(within(page).queryByRole('button', { name: '批准' })).toBeNull();
  });

  it('rejects with a reason', async () => {
    const rejected = recordRequests('post', `${REQUEST}/reject`);
    const { user } = renderApp(`${PAGE}/4`);
    const page = await request(4);
    expect(within(page).getByText(/sha256:3b7e9a1c/)).toBeTruthy();
    expect(within(page).getByText('（机器身份）')).toBeTruthy();
    await user.click(within(page).getByRole('button', { name: '拒绝' }));
    const dialog = await screen.findByRole('alertdialog', { name: '拒绝请求 #4？' });
    const confirm = within(dialog).getByRole('button', { name: '拒绝' });
    expect(confirm.hasAttribute('disabled')).toBe(true);
    await user.type(within(dialog).getByLabelText('拒绝原因'), '这个版本还没测完');
    await user.click(confirm);
    expect(await screen.findByText('已拒绝 #4')).toBeTruthy();
    expect(rejected).toEqual([
      { method: 'POST', path: sentTo(4, 'reject'), body: { reason: '这个版本还没测完' } },
    ]);
    expect(within(page).getByText('由 alice 拒绝：这个版本还没测完')).toBeTruthy();
  });

  it('lets the submitter approve their own request, marked as such', async () => {
    const { user } = renderApp(`${PAGE}?view=mine`, 'bob');
    const region = await tab('我提交的');
    await waitFor(() => expect(numbers(region)).toEqual(['#3', '#1']));
    await user.click(within(region).getByRole('link', { name: '#3' }));
    const page = await request(3);
    expect(within(page).getByRole('button', { name: '撤回' })).toBeTruthy();
    await user.click(within(page).getByRole('button', { name: '批准' }));
    const dialog = await screen.findByRole('alertdialog', { name: '批准请求 #3？' });
    expect(within(dialog).getByText('这条请求由你提交，批准后标记为自行批准并立即执行。')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: '批准' }));
    expect(await within(page).findByText('自行批准')).toBeTruthy();
  });

  it('withdraws a request', async () => {
    const withdrawn = recordRequests('post', `${REQUEST}/withdraw`);
    const { user } = renderApp(`${PAGE}/3`, 'bob');
    const page = await request(3);
    await user.click(within(page).getByRole('button', { name: '撤回' }));
    const dialog = await screen.findByRole('alertdialog', { name: '撤回请求 #3？' });
    await user.click(within(dialog).getByRole('button', { name: '撤回' }));
    expect(await screen.findByText('已撤回 #3')).toBeTruthy();
    expect(withdrawn).toEqual([{ method: 'POST', path: sentTo(3, 'withdraw'), body: undefined }]);
    expect(within(page).getByText('提交人已撤回')).toBeTruthy();
  });

  it('turns protection on and off', async () => {
    const { user } = renderApp(`${PAGE}?view=protection`);
    const region = await tab('审批保护');
    const staging = await within(region).findByRole('switch', { name: 'payment-api/staging 的审批保护' });
    expect(staging.getAttribute('aria-checked')).toBe('false');
    await user.click(staging);
    expect(await screen.findByText('已开启 payment-api/staging 的审批保护')).toBeTruthy();
    await waitFor(() => expect(staging.getAttribute('aria-checked')).toBe('true'));
    const key = within(region).getByRole('switch', { name: 'payment-api/android-release 的审批保护' });
    expect(key.getAttribute('aria-checked')).toBe('true');

    // Turning it off asks first.
    await user.click(key);
    const confirm = await screen.findByRole('alertdialog', {
      name: '关闭 payment-api/android-release 的审批保护？',
    });
    await user.click(within(confirm).getByRole('button', { name: '取消' }));
    expect(key.getAttribute('aria-checked')).toBe('true');
    await user.click(key);
    await user.click(
      within(await screen.findByRole('alertdialog', { name: /android-release/ })).getByRole('button', {
        name: '关闭',
      }),
    );
    expect(await screen.findByText('已关闭 payment-api/android-release 的审批保护')).toBeTruthy();
    await waitFor(() => expect(key.getAttribute('aria-checked')).toBe('false'));
    // Encryption keys sign nothing, so they have no switch.
    expect(within(region).queryByText('config-encryption')).toBeNull();
  });

  it('shows read-only tabs to auditors', async () => {
    const { user } = renderApp(`${PAGE}?view=protection`, 'carol');
    const region = await tab('审批保护');
    expect(within(region).getByText('只读')).toBeTruthy();
    const sw = await within(region).findByRole('switch', { name: 'payment-api/prod 的审批保护' });
    expect(sw.hasAttribute('data-disabled')).toBe(true);
    await user.click(screen.getByRole('link', { name: /^待审批/ }));
    const pending = await tab('待审批');
    await user.click(await within(pending).findByRole('link', { name: '#3' }));
    const page = await request(3);
    expect(within(page).queryByRole('button', { name: '批准' })).toBeNull();
  });
});
