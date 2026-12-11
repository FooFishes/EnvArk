import { createFileRoute, redirect } from '@tanstack/react-router';
import { getProjectOptions } from '@/api/gen/@tanstack/react-query.gen';
import { lastEnv } from '@/features/projects/lastEnv';

/** Opens the environment the user viewed last in this project, else the first one. */
export const Route = createFileRoute('/o/$org/projects/$project/')({
  beforeLoad: async ({ context, params }) => {
    const project = await context.queryClient.ensureQueryData(getProjectOptions({ path: params }));
    const names = project.environments.map((e) => e.name);
    const env = names.find((n) => n === lastEnv.get(params.org, params.project)) ?? names[0];
    if (!env) throw redirect({ to: '/o/$org/projects/$project/compare', params });
    throw redirect({ to: '/o/$org/projects/$project/e/$env', params: { ...params, env } });
  },
});
