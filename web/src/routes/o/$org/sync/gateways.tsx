import { createFileRoute } from '@tanstack/react-router';
import { TopBar } from '@/features/shell/TopBar';
import { requireGateways } from '@/features/sync/access';
import { GatewayList } from '@/features/sync/GatewayList';

export const Route = createFileRoute('/o/$org/sync/gateways')({
  beforeLoad: ({ context, params }) => requireGateways(context.queryClient, params.org),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title="同步与轮换" />
      <GatewayList org={org} />
    </>
  );
}
