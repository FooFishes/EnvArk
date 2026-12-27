import { createFileRoute } from '@tanstack/react-router';
import { readText } from '@/features/history/format';
import { HistoryPage, type HistorySearch } from '@/features/history/HistoryPage';
import { ProjectCrumbs } from '@/features/history/ProjectCrumbs';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/projects/$project/e/$env/history')({
  validateSearch: (s: Record<string, unknown>): HistorySearch => ({
    q: readText(s.q),
    folder: readText(s.folder),
  }),
  component: Page,
});

function Page() {
  const { org, project, env } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={<ProjectCrumbs org={org} project={project} title={tr('环境历史')} />} />
      <HistoryPage
        org={org}
        project={project}
        env={env}
        search={search}
        onSearch={(next) =>
          void navigate({ search: { q: next.q || undefined, folder: next.folder }, replace: true })
        }
      />
    </>
  );
}
