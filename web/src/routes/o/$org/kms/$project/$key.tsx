import { createFileRoute, Link } from '@tanstack/react-router';
import { getKmsKeyOptions } from '@/api/gen/@tanstack/react-query.gen';
import s from '@/features/history/shared.module.css';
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
  const sep = (
    <span className={s.crumbSep} aria-hidden>
      /
    </span>
  );
  return (
    <>
      <TopBar
        org={org}
        title={
          <>
            <Link to="/o/$org/kms" params={{ org }} className={s.crumb}>
              KMS
            </Link>
            {sep}
            <Link to="/o/$org/kms" params={{ org }} search={{ projects: [project] }} className={s.crumb}>
              {project}
            </Link>
            {sep}
            <span>{key}</span>
          </>
        }
      />
      <KeyDetail key={`${project}/${key}`} org={org} project={project} name={key} />
    </>
  );
}
