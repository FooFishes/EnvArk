import { createFileRoute } from '@tanstack/react-router';
import { ComparePage, type CompareSearch } from '@/features/history/ComparePage';
import { readText } from '@/features/history/format';
import { ProjectCrumbs } from '@/features/history/ProjectCrumbs';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/projects/$project/compare')({
  validateSearch: (s: Record<string, unknown>): CompareSearch => {
    const page = Number(s.page);
    return {
      q: readText(s.q),
      folder: readText(s.folder),
      missing: s.missing === true || s.missing === 'true' ? true : undefined,
      page: Number.isInteger(page) && page > 1 ? page : undefined,
    };
  },
  component: Page,
});

function Page() {
  const { org, project } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={<ProjectCrumbs org={org} project={project} title={tr('对比环境')} />} />
      <ComparePage
        org={org}
        project={project}
        search={search}
        onSearch={(next) =>
          void navigate({
            search: {
              q: next.q || undefined,
              folder: next.folder,
              missing: next.missing || undefined,
              page: next.page && next.page > 1 ? next.page : undefined,
            },
            replace: true,
          })
        }
      />
    </>
  );
}
