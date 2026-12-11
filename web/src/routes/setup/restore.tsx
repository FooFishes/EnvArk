import { createFileRoute, redirect } from '@tanstack/react-router';
import { SetupRestorePage } from '@/features/entry/SetupRestorePage';
import { hasCapability, loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/setup/restore')({
  beforeLoad: async ({ context }) => {
    const meta = await loadMeta(context.queryClient);
    if (meta.initialized) throw redirect({ to: '/' });
    if (!hasCapability(meta, 'backup')) throw redirect({ to: '/setup' });
  },
  component: SetupRestorePage,
});
