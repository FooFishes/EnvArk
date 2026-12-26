import { createFileRoute, Link } from '@tanstack/react-router';
import { getCaOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireCA } from '@/features/certs/access';
import { CADetail } from '@/features/certs/CADetail';
import styles from '@/features/certs/Certs.module.css';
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
            <Link to="/o/$org/ca" params={{ org }} className={styles.crumb}>
              {tr('私有 CA')}
            </Link>
            {sep}
            <span>{ca}</span>
          </>
        }
      />
      <CADetail key={ca} org={org} name={ca} />
    </>
  );
}
