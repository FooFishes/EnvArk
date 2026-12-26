import { createFileRoute } from '@tanstack/react-router';
import { listRolesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { type RoleKind, RoleList, type RoleListSearch } from '@/features/members/RoleList';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const kinds: RoleKind[] = ['builtin', 'custom'];

export const Route = createFileRoute('/o/$org/members/roles/')({
  validateSearch: (search: Record<string, unknown>): RoleListSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    kind: kinds.includes(search.kind as RoleKind) ? (search.kind as RoleKind) : undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.roles'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listRolesOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <RoleList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
                kind: merged.kind,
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
