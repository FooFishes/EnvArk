import { createFileRoute } from '@tanstack/react-router';
import { getBackupOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { BackupPage } from '@/features/instance/backup/BackupPage';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/backup')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'backup'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(getBackupOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <BackupPage org={org} />
    </>
  );
}
