import { createFileRoute } from '@tanstack/react-router';
import { getCaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireCA } from '@/features/certs/access';
import { CADetail } from '@/features/certs/CADetail';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/ca/$ca')({
  // The CA itself needs view on 私有 CA 与签发模板.
  beforeLoad: ({ context, params }) => requireCA(context.queryClient, params.org),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(getCaOptions({ path: { org: params.org, ca: params.ca } })),
  component: Page,
});

function Page() {
  const { org, ca } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={ca}
        parents={[{ label: tr('私有 CA'), link: { to: '/o/$org/ca', params: { org } } }]}
      />
      <CADetail key={ca} org={org} name={ca} />
    </>
  );
}
