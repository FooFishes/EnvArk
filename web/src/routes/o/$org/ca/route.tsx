import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireCA } from '@/features/certs/access';

export const Route = createFileRoute('/o/$org/ca')({
  // 私有 CA shows when the server delivers it and the caller holds view on 私有 CA 与签发模板.
  beforeLoad: ({ context, params }) => requireCA(context.queryClient, params.org),
  component: Outlet,
});
