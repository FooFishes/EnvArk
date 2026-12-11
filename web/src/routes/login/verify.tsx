import { createFileRoute, redirect } from '@tanstack/react-router';
import { hasSession, validateRedirectSearch } from '@/features/entry/auth';
import { VerifyPage } from '@/features/entry/VerifyPage';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/login/verify')({
  validateSearch: validateRedirectSearch,
  beforeLoad: async ({ context, search }) => {
    const meta = await loadMeta(context.queryClient);
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (await hasSession(context.queryClient)) throw redirect({ href: search.redirect ?? '/' });
  },
  component: VerifyRoute,
});

function VerifyRoute() {
  const search = Route.useSearch();
  return <VerifyPage redirect={search.redirect} />;
}
