import { useQuery, useSuspenseQuery } from '@tanstack/react-query';
import { createFileRoute, notFound } from '@tanstack/react-router';
import { getRoleOptions, listRolesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { builtinRoleNames, isBuiltinId } from '@/features/members/labels';
import { BuiltinRoleView, CustomRoleEditor } from '@/features/members/RoleEditor';
import { MembersCrumbs } from '@/features/members/ui';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/members/roles/$role')({
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.roles'),
  loader: async ({ context, params }) => {
    const qc = context.queryClient;
    const roles = await qc.ensureQueryData(listRolesOptions({ path: { org: params.org } }));
    if (isBuiltinId(params.role)) {
      if (!roles.builtin.some((r) => r.id === params.role)) throw notFound();
      return;
    }
    await qc.ensureQueryData(getRoleOptions({ path: { org: params.org, role: params.role } }));
  },
  component: Page,
});

function Page() {
  const { org, role } = Route.useParams();
  const { data: roles } = useSuspenseQuery(listRolesOptions({ path: { org } }));
  const builtin = roles.builtin.find((r) => r.id === role);
  const { data: custom } = useQuery({
    ...getRoleOptions({ path: { org, role } }),
    enabled: !builtin,
  });
  const title = builtin ? (builtinRoleNames[builtin.id] ?? builtin.id) : (custom?.name ?? '');
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('身份'), to: '/o/$org/members/roles' }}
            title={title}
            morph={morphPath(org, 'members', 'roles', role)}
          />
        }
      />
      {builtin ? (
        <BuiltinRoleView role={builtin} catalog={roles.catalog} />
      ) : (
        custom && <CustomRoleEditor key={custom.id} org={org} role={custom} catalog={roles.catalog} />
      )}
    </>
  );
}
