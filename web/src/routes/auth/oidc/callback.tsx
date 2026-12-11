import { createFileRoute } from '@tanstack/react-router';
import { SsoCallbackPage, validateSsoCallbackSearch } from '@/features/entry/SsoCallbackPage';

// The redirect URI registered with each identity provider: <ENVARK_PUBLIC_URL>/auth/oidc/callback.
export const Route = createFileRoute('/auth/oidc/callback')({
  validateSearch: validateSsoCallbackSearch,
  component: CallbackRoute,
});

function CallbackRoute() {
  const search = Route.useSearch();
  return <SsoCallbackPage search={search} />;
}
