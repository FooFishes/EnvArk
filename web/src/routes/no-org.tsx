import { createFileRoute, redirect } from '@tanstack/react-router';
import { NoOrgPage } from '@/features/entry/NoOrgPage';
import { pickOrg, requireSession } from '@/features/session/session';

export const Route = createFileRoute('/no-org')({
  beforeLoad: async ({ context }) => {
    const me = await requireSession(context.queryClient, '/');
    const org = pickOrg(me);
    if (org) throw redirect({ to: '/o/$org/projects', params: { org } });
  },
  component: NoOrgPage,
});
