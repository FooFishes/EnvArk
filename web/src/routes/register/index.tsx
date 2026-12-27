import { createFileRoute, redirect } from '@tanstack/react-router';
import { hasSession } from '@/features/entry/auth';
import { RegisterPage } from '@/features/entry/RegisterPages';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/register/')({
  beforeLoad: async ({ context }) => {
    const meta = await loadMeta(context.queryClient);
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (meta.sealed) throw redirect({ to: '/unseal' });
    if (await hasSession(context.queryClient)) throw redirect({ to: '/' });
    return { open: meta.registration };
  },
  component: RegisterRoute,
});

function RegisterRoute() {
  return <RegisterPage open={Route.useRouteContext().open} />;
}
