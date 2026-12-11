import { createFileRoute, notFound } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { AuditLog, type AuditSearch } from '@/features/audit/AuditLog';
import { isRangeId } from '@/features/audit/range';
import { hasCapability, loadMeta, permission, requireOrg } from '@/features/session/session';
import { TopBar } from '@/features/shell/TopBar';

const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);
const day = (v: unknown) => (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : undefined);

export const Route = createFileRoute('/o/$org/audit')({
  validateSearch: (search: Record<string, unknown>): AuditSearch => {
    const range = isRangeId(search.range) ? search.range : undefined;
    return {
      actor: text(search.actor),
      resource: text(search.resource),
      action: text(search.action),
      range,
      from: range === 'custom' ? day(search.from) : undefined,
      to: range === 'custom' ? day(search.to) : undefined,
    };
  },
  beforeLoad: async ({ context, params }) => {
    const [meta, access] = await Promise.all([
      loadMeta(context.queryClient),
      requireOrg(context.queryClient, params.org),
    ]);
    if (!hasCapability(meta, 'audit')) throw notFound();
    if (permission(access, 'audit.logs') === 'none') throw new ApiError(403, 'forbidden', '');
  },
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title="审计日志" />
      <AuditLog
        org={org}
        search={search}
        onSearchChange={(next) => void navigate({ search: (prev) => ({ ...prev, ...next }), replace: true })}
      />
    </>
  );
}
