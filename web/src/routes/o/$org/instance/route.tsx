import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireInstanceTab } from '@/features/instance/access';

export const Route = createFileRoute('/o/$org/instance')({
  // 实例设置 shows when the server delivers one of its pages and the caller may open it.
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org),
  component: Outlet,
});
