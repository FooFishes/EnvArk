import { createFileRoute, redirect } from '@tanstack/react-router';
import { firstMenu } from '@/features/shell/menus';

/** A link to the organization alone opens the first menu of the sidebar. */
export const Route = createFileRoute('/o/$org/')({
  beforeLoad: async ({ params, context }) => {
    const first = await firstMenu(context.queryClient, params.org);
    throw redirect({ href: `/o/${params.org}/${first}` });
  },
});
