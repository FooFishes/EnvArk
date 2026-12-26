import { createFileRoute } from '@tanstack/react-router';
import { requireMembersItem } from '@/features/members/access';
import { JitList, jitOptions } from '@/features/members/JitList';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/members/jit')({
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.jit'),
  loader: ({ context, params }) => context.queryClient.ensureQueryData(jitOptions(params.org)),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <JitList org={org} />
    </>
  );
}
