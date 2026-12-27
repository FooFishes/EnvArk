import { createFileRoute, redirect } from '@tanstack/react-router';
import { getMeQueryKey } from '@/api/gen/@tanstack/react-query.gen';
import type { MeOutputBody } from '@/api/gen/types.gen';
import { hasSession } from '@/features/entry/auth';
import { InvitePage } from '@/features/entry/InvitePage';
import { loadMeta } from '@/features/session/session';

export const Route = createFileRoute('/invite/$token')({
  beforeLoad: async ({ context: { queryClient } }) => {
    const meta = await loadMeta(queryClient);
    if (!meta.initialized) throw redirect({ to: '/setup' });
    if (meta.sealed) throw redirect({ to: '/unseal' });
    const me = (await hasSession(queryClient))
      ? queryClient.getQueryData<MeOutputBody>(getMeQueryKey())
      : undefined;
    return { username: me?.user.username };
  },
  component: InviteRoute,
});

function InviteRoute() {
  const { token } = Route.useParams();
  const { username } = Route.useRouteContext();
  return <InvitePage key={token} token={token} username={username} />;
}
