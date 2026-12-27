import { createFileRoute } from '@tanstack/react-router';
import { listGroupsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { Groups, type GroupsSearch } from '@/features/members/Groups';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);

export const Route = createFileRoute('/o/$org/members/groups')({
  validateSearch: (search: Record<string, unknown>): GroupsSearch => ({
    q: text(search.q),
    group: text(search.group),
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.groups'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listGroupsOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <Groups
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
                group: merged.group || undefined,
                page: merged.page && merged.page > 1 ? merged.page : undefined,
              };
            },
            replace: true,
          })
        }
      />
    </>
  );
}
