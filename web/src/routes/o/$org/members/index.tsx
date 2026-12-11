import { createFileRoute, redirect } from '@tanstack/react-router';
import { membersAccess, memberTabs, requireMembersItem } from '@/features/members/access';

export const Route = createFileRoute('/o/$org/members/')({
  // Opens the first tab the caller can see.
  beforeLoad: async ({ context, params }) => {
    const access = await requireMembersItem(context.queryClient, params.org);
    const levels = membersAccess(access);
    const tab = memberTabs.find((t) => levels[t.key] !== 'none') ?? memberTabs[0];
    throw redirect({ to: tab.to, params, replace: true });
  },
});
