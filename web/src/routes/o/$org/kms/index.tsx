import { createFileRoute } from '@tanstack/react-router';
import { listKmsKeysOptions, listProjectsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { KmsList } from '@/features/kms/KmsList';
import { parseProjects, projectsParam, selectionOf } from '@/features/project/ProjectPicker';
import { TopBar } from '@/features/shell/TopBar';

interface KmsSearch {
  /** Projects to list; absent lists every project. */
  projects?: string[];
}

export const Route = createFileRoute('/o/$org/kms/')({
  validateSearch: (s: Record<string, unknown>): KmsSearch => ({ projects: parseProjects(s.projects) }),
  // Opens with its rows in place; choosing other projects later loads inside the page.
  loader: async ({ context: { queryClient }, params: { org }, location }) => {
    await Promise.all([
      queryClient.prefetchQuery(listProjectsOptions({ path: { org } })),
      queryClient.prefetchQuery(
        listKmsKeysOptions({
          path: { org },
          query: { project: parseProjects((location.search as KmsSearch).projects) ?? [] },
        }),
      ),
    ]);
  },
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title="KMS" />
      <KmsList
        org={org}
        selection={selectionOf(search.projects)}
        onSelect={(next) => void navigate({ search: { projects: projectsParam(next) }, replace: true })}
      />
    </>
  );
}
