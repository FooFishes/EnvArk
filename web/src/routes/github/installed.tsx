import { createFileRoute } from '@tanstack/react-router';
import { validateGitHubReturn } from '@/features/github/flow';
import { InstalledPage } from '@/features/github/ReturnPages';
import { requireSession } from '@/features/session/session';

// GitHub sends the browser here: <ENVARK_PUBLIC_URL>/github/installed (internal/providers/githubapp).
export const Route = createFileRoute('/github/installed')({
  validateSearch: validateGitHubReturn,
  beforeLoad: ({ context, location }) => requireSession(context.queryClient, location.href),
  component: Page,
});

function Page() {
  return <InstalledPage search={Route.useSearch()} />;
}
