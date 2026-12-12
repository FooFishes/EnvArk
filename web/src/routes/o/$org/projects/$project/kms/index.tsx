import { createFileRoute } from '@tanstack/react-router';
import { ProjectCrumbs } from '@/features/history/ProjectCrumbs';
import { KmsList } from '@/features/kms/KmsList';
import type { Selection } from '@/features/kms/ProjectPicker';
import { TopBar } from '@/features/shell/TopBar';

interface KmsSearch {
  /** Projects listed besides or instead of this one. */
  projects?: string[];
  /** Every project the caller sees. */
  all?: boolean;
}

export const Route = createFileRoute('/o/$org/projects/$project/kms/')({
  validateSearch: (s: Record<string, unknown>): KmsSearch => ({
    projects: Array.isArray(s.projects)
      ? s.projects.filter((p): p is string => typeof p === 'string')
      : undefined,
    all: s.all === true || s.all === 'true' ? true : undefined,
  }),
  component: Page,
});

function Page() {
  const { org, project } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const selection: Selection = search.all
    ? { all: true }
    : { all: false, projects: search.projects?.length ? search.projects : [project] };
  return (
    <>
      <TopBar org={org} title={<ProjectCrumbs org={org} project={project} title="KMS" />} />
      <KmsList
        org={org}
        project={project}
        selection={selection}
        onSelect={(next) =>
          void navigate({
            search: next.all
              ? { all: true }
              : {
                  projects:
                    next.projects.length === 1 && next.projects[0] === project ? undefined : next.projects,
                },
            replace: true,
          })
        }
      />
    </>
  );
}
