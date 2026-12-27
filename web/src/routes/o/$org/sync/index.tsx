import { createFileRoute } from '@tanstack/react-router';
import { listSyncTargetsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { TopBar } from '@/features/shell/TopBar';
import { requireTargets } from '@/features/sync/access';
import { SyncTargets } from '@/features/sync/SyncTargets';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/sync/')({
  beforeLoad: ({ context, params }) => requireTargets(context.queryClient, params.org),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listSyncTargetsOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('同步与轮换')} />
      <SyncTargets org={org} />
    </>
  );
}
