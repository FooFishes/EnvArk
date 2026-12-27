import { createFileRoute, notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { AuditLog } from '@/features/audit/AuditLog';
import { validateAuditSearch } from '@/features/audit/search';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/audit')({
  validateSearch: validateAuditSearch,
  beforeLoad: async ({ context, params }) => {
    const [meta, access] = await Promise.all([
      loadMeta(context.queryClient),
      requireOrg(context.queryClient, params.org),
    ]);
    if (!hasCapability(meta, 'audit')) throw notFound();
    if (permission(access, 'audit.logs') === 'none') throw new ApiError(403, 'forbidden', '');
  },
  // Opens with its events in place; the page reads the same moment, so the same range.
  loader: async ({ context, params, location }) => {
    const now = new Date();
    const { pageEventsOptions } = await import('@/features/audit/AuditLog');
    const search = validateAuditSearch(location.search as Record<string, unknown>);
    await context.queryClient.prefetchQuery(pageEventsOptions({ kind: 'org', org: params.org }, search, now));
    return { now };
  },
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const { now } = Route.useLoaderData();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('审计日志')} />
      <AuditLog
        org={org}
        search={search}
        openedAt={now}
        onSearchChange={(next) => void navigate({ search: (prev) => ({ ...prev, ...next }), replace: true })}
      />
    </>
  );
}
