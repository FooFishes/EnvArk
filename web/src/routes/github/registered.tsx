import { createFileRoute } from '@tanstack/react-router';
import { validateGitHubReturn } from '@/features/github/flow';
import { RegisteredPage } from '@/features/github/ReturnPages';
import { requireSession } from '@/features/session/session';

// GitHub sends the browser here: <ENVARK_PUBLIC_URL>/github/registered (internal/providers/githubapp).
export const Route = createFileRoute('/github/registered')({
  validateSearch: validateGitHubReturn,
  beforeLoad: ({ context, location }) => requireSession(context.queryClient, location.href),
  component: Page,
});

function Page() {
  return <RegisteredPage search={Route.useSearch()} />;
}
