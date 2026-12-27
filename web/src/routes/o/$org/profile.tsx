import { createFileRoute } from '@tanstack/react-router';
import { getMeOptions } from '@/api/gen/@tanstack/react-query.gen';
import { Profile } from '@/features/profile/Profile';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/profile')({
  loader: ({ context }) => context.queryClient.ensureQueryData(getMeOptions()),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('个人设置')} />
      <Profile />
    </>
  );
}
