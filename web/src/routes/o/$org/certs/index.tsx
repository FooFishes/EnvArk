import { createFileRoute } from '@tanstack/react-router';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { type CertFilter, CertList, type CertListSearch, type CertSort } from '@/features/certs/CertList';
import { parseProjects } from '@/features/project/ProjectPicker';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const filters: CertFilter[] = ['expiring', 'expired'];
const sorts: CertSort[] = ['name', 'project', 'category'];

export const Route = createFileRoute('/o/$org/certs/')({
  validateSearch: (search: Record<string, unknown>): CertListSearch => ({
    projects: parseProjects(search.projects),
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    filter: filters.includes(search.filter as CertFilter) ? (search.filter as CertFilter) : undefined,
    sort: sorts.includes(search.sort as CertSort) ? (search.sort as CertSort) : undefined,
    desc: search.desc === true || undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  // Opens with its rows in place; choosing other projects later loads inside the page.
  loader: ({ context, params, location }) =>
    context.queryClient.prefetchQuery(
      listCertificatesOptions({
        path: { org: params.org },
        query: { project: parseProjects((location.search as CertListSearch).projects) ?? [] },
      }),
    ),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('证书')} />
      <CertList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                projects: merged.projects,
                q: merged.q || undefined,
                filter: merged.filter,
                sort: merged.sort,
                desc: merged.desc,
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
