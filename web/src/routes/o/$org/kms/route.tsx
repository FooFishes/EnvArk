import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireKMS } from '@/features/kms/access';

export const Route = createFileRoute('/o/$org/kms')({
  // KMS shows when the server delivers it and the caller sees KMS keys of some project.
  beforeLoad: ({ context, params }) => requireKMS(context.queryClient, params.org),
  component: Outlet,
});
