import { createFileRoute } from '@tanstack/react-router';
import { RegisterLinkPage } from '@/features/entry/RegisterPages';

export const Route = createFileRoute('/register/$token')({
  component: RegisterLinkRoute,
});

function RegisterLinkRoute() {
  const { token } = Route.useParams();
  return <RegisterLinkPage token={token} />;
}
