import { createFileRoute } from '@tanstack/react-router';
import { getEnvironmentOptions, getProjectOptions } from '@/api/gen/@tanstack/react-query.gen';
import { ProjectPage } from '@/features/project/ProjectPage';

interface Search {
  /** Selected folder; absent shows every key of the environment. */
  folder?: string;
  /** Id of the key shown in the inspector. */
  key?: string;
  /** Text in the search box above the keys. */
  q?: string;
}

export const Route = createFileRoute('/o/$org/projects/$project/e/$env/')({
  validateSearch: (search: Record<string, unknown>): Search => ({
    folder: typeof search.folder === 'string' && search.folder.startsWith('/') ? search.folder : undefined,
    key: typeof search.key === 'string' && search.key ? search.key : undefined,
    q: typeof search.q === 'string' && search.q ? search.q : undefined,
  }),
  loader: async ({ context, params }) => {
    const { org, project, env } = params;
    await Promise.all([
      context.queryClient.ensureQueryData(getProjectOptions({ path: { org, project } })),
      context.queryClient.ensureQueryData(getEnvironmentOptions({ path: { org, project, env } })),
    ]);
  },
  component: Page,
});

function Page() {
  const { org, project, env } = Route.useParams();
  const { folder, key } = Route.useSearch();
  return <ProjectPage org={org} project={project} env={env} folder={folder} selected={key} />;
}
