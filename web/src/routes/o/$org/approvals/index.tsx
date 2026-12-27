import { createFileRoute, redirect } from '@tanstack/react-router';
import {
  getApprovalProtectionOptions,
  listApprovalRequestsInfiniteOptions,
} from '@/api/gen/@tanstack/react-query.gen';
import { ApprovalsFrame, RequestList } from '@/features/approvals/Approvals';
import { type ApprovalTab, approvalTabs, requireApprovals } from '@/features/approvals/access';
import { Protection } from '@/features/approvals/Protection';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const views: ApprovalTab[] = ['pending', 'mine', 'done', 'protection'];

export const Route = createFileRoute('/o/$org/approvals/')({
  validateSearch: (search: Record<string, unknown>): { view?: ApprovalTab } => ({
    view: views.find((v) => v === search.view),
  }),
  // Without a tab, or with one the caller cannot open, the first tab they can open.
  beforeLoad: async ({ context, params, search }) => {
    const tabs = approvalTabs(await requireApprovals(context.queryClient, params.org));
    if (!search.view || !tabs.includes(search.view))
      throw redirect({ to: '/o/$org/approvals', params, search: { view: tabs[0] }, replace: true });
  },
  loaderDeps: ({ search }) => ({ view: search.view }),
  loader: ({ context, params, deps }) =>
    deps.view === 'protection'
      ? context.queryClient.ensureQueryData(getApprovalProtectionOptions({ path: { org: params.org } }))
      : context.queryClient.prefetchInfiniteQuery({
          ...listApprovalRequestsInfiniteOptions({
            path: { org: params.org },
            query: { view: deps.view ?? 'mine' },
          }),
          initialPageParam: 0,
        }),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const { view = 'mine' } = Route.useSearch();
  return (
    <>
      <TopBar org={org} title={tr('审批')} />
      <ApprovalsFrame org={org} current={view}>
        {view === 'protection' ? <Protection org={org} /> : <RequestList key={view} org={org} view={view} />}
      </ApprovalsFrame>
    </>
  );
}
