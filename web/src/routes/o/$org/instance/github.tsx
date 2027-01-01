import { createFileRoute } from '@tanstack/react-router';
import { getGitHubAppOptions } from '@/api/gen/@tanstack/react-query.gen';
import { GitHubAppPage } from '@/features/github/GitHubAppPage';
import { requireInstanceTab } from '@/features/instance/access';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/github')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'github'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getGitHubAppOptions()),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <GitHubAppPage org={org} />
    </>
  );
}
