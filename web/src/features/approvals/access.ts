import { type QueryClient, useQuery } from '@tanstack/react-query';
import { notFound } from '@tanstack/react-router';
import {
  getApprovalProtectionQueryKey,
  getApprovalRequestQueryKey,
  getApprovalSummaryOptions,
  getApprovalSummaryQueryKey,
  listApprovalRequestsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import type { ApprovalSummaryOutputBody } from '@/api/gen/types.gen';
import { hasCapability, loadMeta, requireOrg } from '@/features/session/session';
import { tr } from '@/i18n';

/** New requests show in the menu count and the 待审批 list within this time. */
export const POLL_MS = 15_000;

export type ApprovalTab = 'pending' | 'mine' | 'done' | 'protection';

export const tabLabels: Record<ApprovalTab, string> = {
  pending: tr('待审批'),
  mine: tr('我提交的'),
  done: tr('已处理'),
  protection: tr('审批保护'),
};

/** The tabs the caller can open: 我提交的 always, the rest with the 审批 settings items. */
export function approvalTabs(s: ApprovalSummaryOutputBody | undefined): ApprovalTab[] {
  const tabs: ApprovalTab[] = [];
  if (s?.review) tabs.push('pending');
  tabs.push('mine');
  if (s?.review) tabs.push('done');
  if (s?.protection) tabs.push('protection');
  return tabs;
}

/** What the caller may do, refreshed while the page is open. */
export function useApprovalSummary(org: string, enabled = true) {
  return useQuery({ ...getApprovalSummaryOptions({ path: { org } }), refetchInterval: POLL_MS, enabled });
}

/** For route guards: missing unless the server delivers approvals. */
export async function requireApprovals(qc: QueryClient, org: string): Promise<ApprovalSummaryOutputBody> {
  const [meta] = await Promise.all([loadMeta(qc), requireOrg(qc, org)]);
  if (!hasCapability(meta, 'approvals')) throw notFound();
  return qc.ensureQueryData(getApprovalSummaryOptions({ path: { org } }));
}

/** After a request was submitted or decided: the lists, the count and the request. */
export function invalidateApprovals(qc: QueryClient, org: string, number?: number) {
  const path = { org };
  const jobs = [
    qc.invalidateQueries({ queryKey: listApprovalRequestsQueryKey({ path }) }),
    qc.invalidateQueries({ queryKey: getApprovalSummaryQueryKey({ path }) }),
  ];
  if (number !== undefined)
    jobs.push(qc.invalidateQueries({ queryKey: getApprovalRequestQueryKey({ path: { org, number } }) }));
  return Promise.all(jobs);
}

export function invalidateProtection(qc: QueryClient, org: string) {
  return qc.invalidateQueries({ queryKey: getApprovalProtectionQueryKey({ path: { org } }) });
}
