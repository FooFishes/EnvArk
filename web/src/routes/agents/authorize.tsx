import { createFileRoute } from '@tanstack/react-router';
import { AuthorizePage } from '@/features/agents/AuthorizePage';
import { requireSession } from '@/features/session/session';

interface AuthorizeSearch {
  /** Id of the request the server stored before it sent the browser here. */
  request?: string;
  /** Why the server refused the agent before asking the user. */
  error?: string;
}

const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);

export const Route = createFileRoute('/agents/authorize')({
  validateSearch: (s: Record<string, unknown>): AuthorizeSearch => ({
    request: text(s.request),
    error: text(s.error),
  }),
  // Logged out, the page sends the user through login and comes back here.
  beforeLoad: async ({ context, location, search }) => {
    if (!search.error) await requireSession(context.queryClient, location.href);
  },
  component: Page,
});

function Page() {
  return <AuthorizePage {...Route.useSearch()} />;
}
