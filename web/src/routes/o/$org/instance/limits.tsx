import { createFileRoute } from '@tanstack/react-router';
import { getInstanceLimitsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { InstanceLimits } from '@/features/instance/limits/InstanceLimits';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/limits')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'limits'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getInstanceLimitsOptions()),
  component: LimitsPage,
});

function LimitsPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <InstanceLimits org={org} />
    </>
  );
}
