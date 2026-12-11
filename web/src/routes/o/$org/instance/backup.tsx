import { createFileRoute } from '@tanstack/react-router';
import { requireInstanceTab } from '@/features/instance/access';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { TopBar } from '@/features/shell/TopBar';

export const Route = createFileRoute('/o/$org/instance/backup')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'backup'),
  component: BackupPage,
});

// Filled in when its capability is delivered; until then the server hides the page.
function BackupPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title="实例设置" />
      <InstanceFrame org={org} current="backup" />
    </>
  );
}
