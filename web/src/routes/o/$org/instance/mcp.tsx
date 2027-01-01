import { createFileRoute } from '@tanstack/react-router';
import { getMcpSettingsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { McpSettings } from '@/features/instance/mcp/McpSettings';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/mcp')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'mcp'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getMcpSettingsOptions()),
  component: McpSettingsPage,
});

function McpSettingsPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <McpSettings org={org} />
    </>
  );
}
