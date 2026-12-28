import { createFileRoute } from '@tanstack/react-router';
import { getLoginSettingsOptions, getRegistrationSettingsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { LoginSettings } from '@/features/instance/login/LoginSettings';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/login')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'login'),
  loader: ({ context }) =>
    Promise.all([
      context.queryClient.ensureQueryData(getLoginSettingsOptions()),
      context.queryClient.ensureQueryData(getRegistrationSettingsOptions()),
    ]),
  component: LoginSettingsPage,
});

function LoginSettingsPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <LoginSettings org={org} />
    </>
  );
}
