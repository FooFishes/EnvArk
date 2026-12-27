import { createFileRoute } from '@tanstack/react-router';
import { getMemberOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { UserDetail } from '@/features/members/UserDetail';
import { MembersCrumbs } from '@/features/members/ui';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/members/users/$user')({
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.users'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(getMemberOptions({ path: { org: params.org, user: params.user } })),
  component: Page,
});

function Page() {
  const { org, user } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('用户'), to: '/o/$org/members/users' }}
            title={user}
            morph={morphPath(org, 'members', 'users', user)}
          />
        }
      />
      <UserDetail key={user} org={org} username={user} />
    </>
  );
}
