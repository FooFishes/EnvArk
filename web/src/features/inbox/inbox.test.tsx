import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  ApprovalListOutputBody,
  ApprovalRequestView,
  ApprovalSummaryOutputBody,
  CertListOutputBody,
  ListCertificatesResponse,
} from '@/api/gen/types.gen';
import { ORG, renderApp } from '@/features/shell/testing';
import { serveOrg } from '@/test/session';
import { server } from '@/test/setup';

const bell = (name: string | RegExp) => screen.findByRole('button', { name });

// Read marks outlive a test, as they outlive a page.
beforeEach(() => localStorage.clear());

/** The titles of the notifications in an element, top to bottom. */
const titles = (el: HTMLElement) =>
  within(el)
    .getAllByRole('listitem')
    .map((li) => li.textContent);

describe('the bell', () => {
  it('counts what waits for the user and lists it, urgent first', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`);
    await user.click(await bell('通知，5 条未读'));
    const rows = titles(await screen.findByRole('dialog', { name: '通知' }));
    expect(rows).toHaveLength(5);
    expect(rows[0]).toContain('证书 legacy-admin 已过期');
    expect(rows[1]).toContain('证书 api-example-com 7 天后到期');
    expect(rows[2]).toContain('证书 wechat-pay-merchant 21 天后到期');
    expect(rows[3]).toContain('release-ci 请求签名');
    expect(rows[4]).toContain('bob 请求变更密钥');
  });

  it('opens what a notification is about and counts it as read, also after a reload', async () => {
    const { user, router, unmount } = renderApp(`/o/${ORG}/projects`);
    await user.click(await bell('通知，5 条未读'));
    await user.click(await screen.findByRole('link', { name: /api-example-com/ }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/certs\/[^/]+\/api-example-com$/));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(await bell('通知，4 条未读')).toBeTruthy();
    unmount();
    renderApp(`/o/${ORG}/projects`);
    expect(await bell('通知，4 条未读')).toBeTruthy();
  });

  it('counts a certificate as unread again when it is a day from expiry', async () => {
    const first = renderApp(`/o/${ORG}/projects`);
    await first.user.click(await bell('通知，5 条未读'));
    await first.user.click(await screen.findByRole('button', { name: '全部标为已读' }));
    expect(await bell('通知')).toBeTruthy();
    const list = first.queryClient
      .getQueriesData<ListCertificatesResponse>({})
      .map(([, data]) => data)
      .find((d) => d && 'certificates' in d);
    first.unmount();
    server.use(
      http.get('/api/v1/orgs/:org/certs', () =>
        HttpResponse.json({
          ...list,
          certificates: list?.certificates.map((c) =>
            c.name === 'api-example-com' ? { ...c, days_left: 1 } : c,
          ),
        }),
      ),
    );
    renderApp(`/o/${ORG}/projects`);
    expect(await bell('通知，1 条未读')).toBeTruthy();
  });

  it('shows members only what they may see', async () => {
    const request = (number: number): ApprovalRequestView => ({
      number,
      kind: 'secret_change',
      project: 'payment-api',
      environment: 'prod',
      item_count: 1,
      note: '',
      status: 'pending',
      submitter: { type: 'user', name: 'dave' },
      submitted_at: '2026-12-01T00:00:00Z',
      expires_at: '2099-01-01T00:00:00Z',
    });
    const certificatesAsked = vi.fn();
    serveOrg({ 'approvals.requests': 'edit' });
    server.use(
      http.get('/api/v1/orgs/:org/approval-requests-summary', () =>
        HttpResponse.json<ApprovalSummaryOutputBody>({
          pending: 2,
          review: true,
          decide: true,
          protection: false,
          protect: false,
        }),
      ),
      http.get('/api/v1/orgs/:org/approval-requests', () =>
        HttpResponse.json<ApprovalListOutputBody>({ requests: [request(2), request(1)] }),
      ),
      http.get('/api/v1/orgs/:org/certs', () => {
        certificatesAsked();
        return HttpResponse.json<CertListOutputBody>({ certificates: [], reminder_days: [] });
      }),
    );
    const { user } = renderApp(`/o/${ORG}/approvals`, 'bob');
    // bob may approve requests, but sees no certificate.
    await user.click(await bell('通知，2 条未读'));
    const rows = titles(await screen.findByRole('dialog', { name: '通知' }));
    expect(rows).toHaveLength(2);
    for (const row of rows) expect(row).toContain('dave 请求变更密钥');
    expect(certificatesAsked).not.toHaveBeenCalled();
  });

  it('says so when nothing waits', async () => {
    const { user } = renderApp(`/o/${ORG}/projects`, 'carol');
    server.use(
      http.get('/api/v1/orgs/:org/certs', () => HttpResponse.json({ certificates: [] })),
      http.get('/api/v1/orgs/:org/approval-requests', () => HttpResponse.json({ requests: [] })),
    );
    await user.click(await bell('通知'));
    const panel = await screen.findByRole('dialog', { name: '通知' });
    expect(await within(panel).findByText('没有需要处理的通知')).toBeTruthy();
  });
});

describe('the page', () => {
  it('opens from the menu, which counts the unread', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    const menu = await screen.findByRole('navigation', { name: '菜单' });
    await user.click(await within(menu).findByRole('link', { name: /通知.*，5 条未读/ }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/inbox`));
    await user.click(await screen.findByRole('button', { name: '全部标为已读' }));
    expect(within(menu).getByRole('link', { name: '通知' }).getAttribute('aria-current')).toBe('page');
  });

  it('groups notifications, filters the unread and marks all as read', async () => {
    const { user, router } = renderApp(`/o/${ORG}/projects`);
    await user.click(await bell('通知，5 条未读'));
    await user.click(await screen.findByRole('link', { name: '查看全部通知' }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`/o/${ORG}/inbox`));
    expect(titles(await screen.findByRole('region', { name: '尽快处理' }))).toHaveLength(2);
    expect(titles(screen.getByRole('region', { name: '稍后处理' }))).toHaveLength(3);

    await user.click(screen.getByRole('button', { name: '全部标为已读' }));
    expect(screen.getByRole('button', { name: '全部（5）' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: '未读（0）' }));
    expect(await screen.findByText('没有未读的通知')).toBeTruthy();
  });

  it('names a failed snapshot and links to the backups', async () => {
    server.use(
      http.get('/api/v1/orgs/:org/instance/backup/status', () =>
        HttpResponse.json({
          failed: true,
          failures: [
            { error_code: 'target_unreachable', started_at: '2026-12-26T03:00:00Z', target_name: 'minio' },
          ],
        }),
      ),
    );
    renderApp(`/o/${ORG}/inbox`);
    const urgent = await screen.findByRole('region', { name: '尽快处理' });
    const link = await within(urgent).findByRole('link', { name: /最近一次快照失败.*minio/ });
    expect(link.getAttribute('href')).toBe(`/o/${ORG}/instance/backup`);
  });
});
