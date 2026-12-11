import { createFileRoute } from '@tanstack/react-router';
import { requireInstanceTab } from '@/features/instance/access';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { TopBar } from '@/features/shell/TopBar';

export const Route = createFileRoute('/o/$org/instance/limits')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'limits'),
  component: LimitsPage,
});

// Filled in when its capability is delivered; until then the server hides the page.
function LimitsPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title="实例设置" />
      <InstanceFrame org={org} current="limits" />
    </>
  );
}
