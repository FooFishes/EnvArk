import { createFileRoute, Outlet } from '@tanstack/react-router';
import { rememberOrg, requireOrg, requireSession } from '@/features/session/session';
import { AppShell } from '@/features/shell/AppShell';
import { OrgErrorPage, OrgNotFoundPage } from '@/features/shell/ErrorPages';

export const Route = createFileRoute('/o/$org')({
  beforeLoad: async ({ context, params, location }) => {
    await requireSession(context.queryClient, location.href);
    await requireOrg(context.queryClient, params.org);
    rememberOrg(params.org);
  },
  component: OrgLayout,
  // Errors and missing pages inside the organization keep the sidebar and top bar.
  notFoundComponent: () => <OrgNotFoundPage />,
  errorComponent: ({ error }) => <OrgErrorPage error={error} />,
});

function OrgLayout() {
  const { org } = Route.useParams();
  return (
    <AppShell org={org}>
      <Outlet />
    </AppShell>
  );
}
