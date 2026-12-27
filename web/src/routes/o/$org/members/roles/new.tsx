import { useSuspenseQuery } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { listRolesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { CustomRoleEditor } from '@/features/members/RoleEditor';
import { MembersCrumbs } from '@/features/members/ui';
import { permission } from '@/features/session/session';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/members/roles/new')({
  beforeLoad: async ({ context, params }) => {
    const access = await requireMembersItem(context.queryClient, params.org, 'members.roles');
    if (permission(access, 'members.roles') !== 'edit') throw new ApiError(403, 'forbidden', '');
  },
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listRolesOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const { data } = useSuspenseQuery(listRolesOptions({ path: { org } }));
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('身份'), to: '/o/$org/members/roles' }}
            title={tr('新建身份')}
          />
        }
      />
      <CustomRoleEditor org={org} catalog={data.catalog} />
    </>
  );
}
