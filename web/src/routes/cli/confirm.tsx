import { createFileRoute } from '@tanstack/react-router';
import { ConfirmPage } from '@/features/cli/ConfirmPage';
import { validateConfirmSearch } from '@/features/cli/code';
import { requireSession } from '@/features/session/session';

export const Route = createFileRoute('/cli/confirm')({
  validateSearch: validateConfirmSearch,
  // Logged out, the page sends the user through login (two-step and SSO
  // included) and comes back here with the code.
  beforeLoad: async ({ context, location }) => {
    await requireSession(context.queryClient, location.href);
  },
  component: Page,
});

function Page() {
  const { code } = Route.useSearch();
  return <ConfirmPage code={code} />;
}
