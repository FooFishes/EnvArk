import { createFileRoute } from '@tanstack/react-router';
import { getCertificateOptions } from '@/api/gen/@tanstack/react-query.gen';
import { CertDetail } from '@/features/certs/CertDetail';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/certs/$project/$cert')({
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getCertificateOptions({ path: { org: params.org, project: params.project, cert: params.cert } }),
    ),
  component: Page,
});

function Page() {
  const { org, project, cert } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={cert}
        morph={morphPath(org, 'certs', project, cert)}
        parents={[
          { label: tr('证书'), link: { to: '/o/$org/certs', params: { org } } },
          {
            label: project,
            link: { to: '/o/$org/certs', params: { org }, search: { projects: [project] } },
            view: true,
          },
        ]}
      />
      <CertDetail key={`${project}/${cert}`} org={org} project={project} name={cert} />
    </>
  );
}
