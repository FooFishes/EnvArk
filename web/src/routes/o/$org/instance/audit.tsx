import { createFileRoute } from '@tanstack/react-router';
import { AuditEvents } from '@/features/audit/AuditLog';
import { validateAuditSearch } from '@/features/audit/search';
import { requireInstanceTab } from '@/features/instance/access';
import { InstanceFrame } from '@/features/instance/InstanceFrame';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/audit')({
  validateSearch: validateAuditSearch,
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'audit'),
  component: InstanceAuditPage,
});

/** 实例审计: the operations recorded without an organization, filtered and exported like 审计日志. */
function InstanceAuditPage() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <InstanceFrame org={org} current="audit">
        <AuditEvents
          scope={{ kind: 'instance' }}
          search={search}
          onSearchChange={(next) =>
            void navigate({ search: (prev) => ({ ...prev, ...next }), replace: true })
          }
        />
      </InstanceFrame>
    </>
  );
}
