import { createFileRoute, redirect } from '@tanstack/react-router';
import { pickOrg, requireSession } from '@/features/session/session';

/** The first page decides where the user lands: setup, login or their organization. */
export const Route = createFileRoute('/')({
  beforeLoad: async ({ context }) => {
    const me = await requireSession(context.queryClient, '/');
    const org = pickOrg(me);
    if (!org) throw redirect({ to: '/no-org' });
    throw redirect({ to: '/o/$org/projects', params: { org } });
  },
});
