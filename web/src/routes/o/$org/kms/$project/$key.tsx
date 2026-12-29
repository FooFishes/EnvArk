import { createFileRoute } from '@tanstack/react-router';
import { getKmsKeyOptions } from '@/api/gen/@tanstack/react-query.gen';
import { KeyDetail } from '@/features/kms/KeyDetail';
import { TopBar } from '@/features/shell/TopBar';

export const Route = createFileRoute('/o/$org/kms/$project/$key')({
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getKmsKeyOptions({ path: { org: params.org, project: params.project, key: params.key } }),
    ),
  component: Page,
});

function Page() {
  const { org, project, key } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={key}
        parents={[
          { label: 'KMS', link: { to: '/o/$org/kms', params: { org } } },
          {
            label: project,
            link: { to: '/o/$org/kms', params: { org }, search: { projects: [project] } },
            view: true,
          },
        ]}
      />
      <KeyDetail key={`${project}/${key}`} org={org} project={project} name={key} />
    </>
  );
}
