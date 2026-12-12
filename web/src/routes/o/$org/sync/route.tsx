import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireSync } from '@/features/sync/access';

export const Route = createFileRoute('/o/$org/sync')({
  // 同步与轮换 shows when the server delivers it and the caller holds view on 同步目标.
  beforeLoad: ({ context, params }) => requireSync(context.queryClient, params.org),
  component: Outlet,
});
