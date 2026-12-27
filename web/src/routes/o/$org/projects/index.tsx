import { createFileRoute } from '@tanstack/react-router';
import { listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { ProjectList } from '@/features/projects-list/ProjectList';
import { requireSecrets } from '@/features/shell/menus';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

interface ProjectsSearch {
  /** Filter text. */
  q?: string;
  /** Page number from 1. */
  page?: number;
}

export const Route = createFileRoute('/o/$org/projects/')({
  validateSearch: (search: Record<string, unknown>): ProjectsSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
    page:
      typeof search.page === 'number' && Number.isInteger(search.page) && search.page > 1
        ? search.page
        : undefined,
  }),
  // 密钥 shows when the user was given some project or may create one.
  beforeLoad: ({ context, params }) => requireSecrets(context.queryClient, params.org),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listProjectsOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const { q, page } = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('密钥')} />
      <ProjectList
        org={org}
        q={q ?? ''}
        page={page ?? 1}
        onSearchChange={(next) =>
          void navigate({
            search: (prev) => {
              const merged = { ...prev, ...next };
              return {
                q: merged.q || undefined,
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
