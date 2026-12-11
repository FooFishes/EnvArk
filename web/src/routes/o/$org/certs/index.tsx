import { createFileRoute } from '@tanstack/react-router';
import { listCertificatesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { type CertFilter, CertList, type CertListSearch, type CertSort } from '@/features/certs/CertList';
import { TopBar } from '@/features/shell/TopBar';

const filters: CertFilter[] = ['expiring', 'expired'];
const sorts: CertSort[] = ['name', 'updated'];

export const Route = createFileRoute('/o/$org/certs/')({
  validateSearch: (search: Record<string, unknown>): CertListSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    filter: filters.includes(search.filter as CertFilter) ? (search.filter as CertFilter) : undefined,
    sort: sorts.includes(search.sort as CertSort) ? (search.sort as CertSort) : undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listCertificatesOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title="证书" />
      <CertList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
                filter: merged.filter,
                sort: merged.sort,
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
