import { createFileRoute } from '@tanstack/react-router';
import { InputPage } from '@/features/agents/InputPage';
import { requireSession } from '@/features/session/session';

export const Route = createFileRoute('/agents/input/$input')({
  beforeLoad: async ({ context, location }) => {
    await requireSession(context.queryClient, location.href);
  },
  component: Page,
});

function Page() {
  const { input } = Route.useParams();
  return <InputPage key={input} input={input} />;
}
