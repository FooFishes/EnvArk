import { createFileRoute } from '@tanstack/react-router';
import { listInstanceAdminsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { InstanceAdmins } from '@/features/instance/admins/InstanceAdmins';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/admins')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'admins'),
  loader: ({ context }) => context.queryClient.ensureQueryData(listInstanceAdminsOptions()),
  component: AdminsPage,
});

function AdminsPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <InstanceAdmins org={org} />
    </>
  );
}
