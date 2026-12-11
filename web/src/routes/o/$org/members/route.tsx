import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireMembersItem } from '@/features/members/access';

export const Route = createFileRoute('/o/$org/members')({
  // 成员与权限 shows when the server delivers it and the caller holds view on one of its items.
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org),
  component: Outlet,
});
