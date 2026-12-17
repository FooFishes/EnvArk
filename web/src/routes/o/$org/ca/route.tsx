import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireCATab } from '@/features/certs/access';

export const Route = createFileRoute('/o/$org/ca')({
  // 私有 CA shows when the server delivers it: every member downloads CA certificates there.
  beforeLoad: ({ context, params }) => requireCATab(context.queryClient, params.org),
  component: Outlet,
});
