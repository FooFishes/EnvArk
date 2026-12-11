import { createFileRoute, redirect } from '@tanstack/react-router';
import { SetupNewPage } from '@/features/entry/SetupNewPage';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/setup/new')({
  beforeLoad: async ({ context }) => {
    const meta = await loadMeta(context.queryClient);
    if (meta.initialized) throw redirect({ to: '/' });
  },
  component: SetupNewPage,
});
