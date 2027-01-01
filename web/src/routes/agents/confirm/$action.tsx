import { createFileRoute } from '@tanstack/react-router';
import { ConfirmPage } from '@/features/agents/ConfirmPage';
import { requireSession } from '@/features/session/session';

export const Route = createFileRoute('/agents/confirm/$action')({
  beforeLoad: async ({ context, location }) => {
    await requireSession(context.queryClient, location.href);
  },
  component: Page,
});

function Page() {
  const { action } = Route.useParams();
  return <ConfirmPage key={action} action={action} />;
}
