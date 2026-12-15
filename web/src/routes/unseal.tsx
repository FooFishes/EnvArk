import { createFileRoute, redirect } from '@tanstack/react-router';
import { getMetaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { UnsealPage } from '@/features/entry/UnsealPage';

export const Route = createFileRoute('/unseal')({
  beforeLoad: async ({ context }) => {
    // Fresh: the page opens when a request finds the server sealed.
    const meta = await context.queryClient.fetchQuery({ ...getMetaOptions(), staleTime: 0 });
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (!meta.sealed) throw redirect({ to: '/login' });
  },
  component: UnsealPage,
});
