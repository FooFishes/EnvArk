import { createFileRoute, Link } from '@tanstack/react-router';
import { getKmsKeyOptions } from '@/api/gen/@tanstack/react-query.gen';
import { ProjectCrumbs } from '@/features/history/ProjectCrumbs';
import s from '@/features/history/shared.module.css';
import { KeyDetail } from '@/features/kms/KeyDetail';
import { TopBar } from '@/features/shell/TopBar';

export const Route = createFileRoute('/o/$org/projects/$project/kms/$key')({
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
        title={
          <ProjectCrumbs
            org={org}
            project={project}
            title={
              <>
                <Link to="/o/$org/projects/$project/kms" params={{ org, project }} className={s.crumb}>
                  KMS
                </Link>
                <span className={s.crumbSep} aria-hidden>
                  /
                </span>
                <span>{key}</span>
              </>
            }
          />
        }
      />
      <KeyDetail key={`${project}/${key}`} org={org} project={project} name={key} />
    </>
  );
}
