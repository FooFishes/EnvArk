import { createFileRoute, notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { getOrgSettingsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { hasCapability, loadMeta, requireOrg } from '@/features/session/session';
import { OrgSettings } from '@/features/settings/OrgSettings';
import { canViewOrgSettings } from '@/features/shell/access';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/settings')({
  beforeLoad: async ({ context, params }) => {
    const [meta, access] = await Promise.all([
      loadMeta(context.queryClient),
      requireOrg(context.queryClient, params.org),
    ]);
    if (!hasCapability(meta, 'org_settings')) throw notFound();
    if (!canViewOrgSettings(meta, access)) throw new ApiError(403, 'forbidden', '');
  },
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(getOrgSettingsOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('组织设置')} />
      <OrgSettings org={org} />
    </>
  );
}
