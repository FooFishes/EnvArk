import { createFileRoute, redirect } from '@tanstack/react-router';
import { EmailLoginPage } from '@/features/entry/EmailLoginPage';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/login/email/$token')({
  beforeLoad: async ({ context }) => {
    const meta = await loadMeta(context.queryClient);
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (meta.sealed) throw redirect({ to: '/unseal' });
  },
  component: EmailLoginRoute,
});

function EmailLoginRoute() {
  const { token } = Route.useParams();
  return <EmailLoginPage key={token} token={token} />;
}
