import { createFileRoute } from '@tanstack/react-router';
import { getRootKeyOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { RootKeyPage } from '@/features/instance/rootkey/RootKeyPage';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/root-key')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'root-key'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getRootKeyOptions()),
  component: RootKeyRoute,
});

function RootKeyRoute() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <RootKeyPage org={org} />
    </>
  );
}
