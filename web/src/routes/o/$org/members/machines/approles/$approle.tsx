import { useQuery } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { getAppRoleOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { AppRoleDetail } from '@/features/members/machines/MachineDetail';
import { MembersCrumbs } from '@/features/members/ui';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/members/machines/approles/$approle')({
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.machine'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getAppRoleOptions({ path: { org: params.org, approle: params.approle } }),
    ),
  component: Page,
});

function Page() {
  const { org, approle } = Route.useParams();
  const { data } = useQuery(getAppRoleOptions({ path: { org, approle } }));
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('机器身份'), to: '/o/$org/members/machines' }}
            title={data?.approle.name ?? ''}
            morph={morphPath(org, 'members', 'machines', 'approles', approle)}
          />
        }
      />
      <AppRoleDetail key={approle} org={org} id={approle} />
    </>
  );
}
