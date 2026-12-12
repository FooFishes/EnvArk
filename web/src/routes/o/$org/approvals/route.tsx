import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireApprovals } from '@/features/approvals/access';

export const Route = createFileRoute('/o/$org/approvals')({
  // 审批 shows when the server delivers it; everyone sees the requests they submitted.
  beforeLoad: ({ context, params }) => requireApprovals(context.queryClient, params.org),
  component: Outlet,
});
