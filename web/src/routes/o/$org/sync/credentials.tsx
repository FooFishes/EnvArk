import { createFileRoute } from '@tanstack/react-router';
import { parseProjects, projectsParam, selectionOf } from '@/features/project/ProjectPicker';
import { TopBar } from '@/features/shell/TopBar';
import { requireDatabases } from '@/features/sync/access';
import { CredentialList } from '@/features/sync/CredentialList';
import { tr } from '@/i18n';

interface Search {
  /** Projects to list; absent lists every project. */
  projects?: string[];
}

export const Route = createFileRoute('/o/$org/sync/credentials')({
  validateSearch: (s: Record<string, unknown>): Search => ({ projects: parseProjects(s.projects) }),
  beforeLoad: ({ context, params }) => requireDatabases(context.queryClient, params.org),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('同步与轮换')} />
      <CredentialList
        org={org}
        selection={selectionOf(search.projects)}
        onSelect={(next) => void navigate({ search: { projects: projectsParam(next) }, replace: true })}
      />
    </>
  );
}
