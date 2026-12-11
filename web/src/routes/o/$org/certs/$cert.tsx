import { createFileRoute, Link } from '@tanstack/react-router';
import { getCertificateOptions } from '@/api/gen/@tanstack/react-query.gen';
import { CertDetail } from '@/features/certs/CertDetail';
import styles from '@/features/certs/Certs.module.css';
import { TopBar } from '@/features/shell/TopBar';
import { morphPath, morphTitle } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/certs/$cert')({
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getCertificateOptions({ path: { org: params.org, cert: params.cert } }),
    ),
  component: Page,
});

function Page() {
  const { org, cert } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={
          <>
            <Link to="/o/$org/certs" params={{ org }} className={styles.crumb}>
              证书
            </Link>
            <span className={styles.crumbSep} aria-hidden>
              /
            </span>
            <span {...morphTitle(morphPath(org, 'certs', cert))}>{cert}</span>
          </>
        }
      />
      <CertDetail key={cert} org={org} name={cert} />
    </>
  );
}
