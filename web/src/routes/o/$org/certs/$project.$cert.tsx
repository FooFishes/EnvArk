import { createFileRoute, Link } from '@tanstack/react-router';
import { getCertificateOptions } from '@/api/gen/@tanstack/react-query.gen';
import { CertDetail } from '@/features/certs/CertDetail';
import styles from '@/features/certs/Certs.module.css';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath, morphTitle } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/certs/$project/$cert')({
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getCertificateOptions({ path: { org: params.org, project: params.project, cert: params.cert } }),
    ),
  component: Page,
});

function Page() {
  const { org, project, cert } = Route.useParams();
  const sep = (
    <span className={styles.crumbSep} aria-hidden>
      /
    </span>
  );
  return (
    <>
      <TopBar
        org={org}
        title={
          <>
            <Link to="/o/$org/certs" params={{ org }} className={styles.crumb}>
              {tr('证书')}
            </Link>
            {sep}
            <Link
              to="/o/$org/certs"
              params={{ org }}
              search={{ projects: [project] }}
              className={styles.crumb}
            >
              {project}
            </Link>
            {sep}
            <span {...morphTitle(morphPath(org, 'certs', project, cert))}>{cert}</span>
          </>
        }
      />
      <CertDetail key={`${project}/${cert}`} org={org} project={project} name={cert} />
    </>
  );
}
