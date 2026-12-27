import { createFileRoute, Outlet } from '@tanstack/react-router';
import { requireSession } from '@/features/session/session';
import { PersonalShell } from '@/features/shell/AppShell';

/** The user's own pages, outside every organization. */
export const Route = createFileRoute('/_personal')({
  beforeLoad: ({ context, location }) => requireSession(context.queryClient, location.href),
  component: () => (
    <PersonalShell>
      <Outlet />
    </PersonalShell>
  ),
});
