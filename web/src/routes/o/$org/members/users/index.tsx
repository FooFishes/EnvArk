import { createFileRoute } from '@tanstack/react-router';
import { listMembersOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { type UserFilter, UserList, type UserListSearch } from '@/features/members/UserList';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const filters: UserFilter[] = ['no_mfa', 'disabled'];

export const Route = createFileRoute('/o/$org/members/users/')({
  validateSearch: (search: Record<string, unknown>): UserListSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    filter: filters.includes(search.filter as UserFilter) ? (search.filter as UserFilter) : undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.users'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listMembersOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <UserList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
                filter: merged.filter,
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
