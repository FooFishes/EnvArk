import { createFileRoute, redirect } from '@tanstack/react-router';
import { SetupChoicePage } from '@/features/entry/SetupChoicePage';
import { hasCapability, loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/setup/')({
  beforeLoad: async ({ context }) => {
    const meta = await loadMeta(context.queryClient);
    if (meta.initialized) throw redirect({ to: '/' });
    return { canRestore: hasCapability(meta, 'backup') };
  },
  component: SetupRoute,
});

function SetupRoute() {
  const { canRestore } = Route.useRouteContext();
  return <SetupChoicePage canRestore={canRestore} />;
}
