import { createFileRoute, redirect } from '@tanstack/react-router';
import { requireInstanceTab } from '@/features/instance/access';

export const Route = createFileRoute('/o/$org/instance/')({
  // Opens the first page the caller can see.
  beforeLoad: async ({ context, params }) => {
    const tab = await requireInstanceTab(context.queryClient, params.org);
    throw redirect({ to: tab.to, params, replace: true });
  },
});
