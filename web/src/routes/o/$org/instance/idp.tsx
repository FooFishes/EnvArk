import { createFileRoute } from '@tanstack/react-router';
import { listIdentityProvidersOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { IdpPage } from '@/features/instance/idp/IdpPage';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/idp')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'idp'),
  loader: ({ context }) => context.queryClient.ensureQueryData(listIdentityProvidersOptions()),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <IdpPage org={org} />
    </>
  );
}
