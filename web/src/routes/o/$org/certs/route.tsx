import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireCerts } from '@/features/certs/access';

export const Route = createFileRoute('/o/$org/certs')({
  // 证书 shows when the server delivers it and the caller holds view on hosted certificates.
  beforeLoad: ({ context, params }) => requireCerts(context.queryClient, params.org),
  component: Outlet,
});
