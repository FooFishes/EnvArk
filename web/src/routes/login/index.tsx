import { createFileRoute, redirect } from '@tanstack/react-router';
import { hasSession, validateLoginSearch } from '@/features/entry/auth';
import { LoginPage } from '@/features/entry/LoginPage';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/login/')({
  validateSearch: validateLoginSearch,
  beforeLoad: async ({ context, search }) => {
    const meta = await loadMeta(context.queryClient);
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (meta.sealed) throw redirect({ to: '/unseal' });
    if (await hasSession(context.queryClient)) throw redirect({ href: search.redirect ?? '/' });
  },
  component: LoginRoute,
});

function LoginRoute() {
  const search = Route.useSearch();
  return <LoginPage redirect={search.redirect} locked={search.locked} />;
}
