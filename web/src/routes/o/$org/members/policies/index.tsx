import { createFileRoute } from '@tanstack/react-router';
import { listPoliciesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { PolicyList, type PolicyListSearch, type PolicySubjectFilter } from '@/features/members/PolicyList';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const types: PolicySubjectFilter[] = ['group', 'user', 'machine'];

export const Route = createFileRoute('/o/$org/members/policies/')({
  validateSearch: (search: Record<string, unknown>): PolicyListSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    type: types.includes(search.type as PolicySubjectFilter)
      ? (search.type as PolicySubjectFilter)
      : undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  beforeLoad: ({ context, params }) =>
    requireMembersItem(context.queryClient, params.org, 'members.policies'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listPoliciesOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <PolicyList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
                type: merged.type,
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
