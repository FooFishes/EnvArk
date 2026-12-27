import { createFileRoute } from '@tanstack/react-router';
import { getRegistrationSettingsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { RegistrationSettings } from '@/features/instance/registration/RegistrationSettings';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/registration')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'registration'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getRegistrationSettingsOptions()),
  component: RegistrationPage,
});

function RegistrationPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <RegistrationSettings org={org} />
    </>
  );
}
