import { createFileRoute } from '@tanstack/react-router';
import { getMailSettingsOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireInstanceTab } from '@/features/instance/access';
import { MailSettings } from '@/features/instance/MailSettings';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/instance/mail')({
  beforeLoad: ({ context, params }) => requireInstanceTab(context.queryClient, params.org, 'mail'),
  loader: ({ context }) => context.queryClient.ensureQueryData(getMailSettingsOptions()),
  component: MailPage,
});

function MailPage() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title={tr('实例设置')} />
      <MailSettings org={org} />
    </>
  );
}
