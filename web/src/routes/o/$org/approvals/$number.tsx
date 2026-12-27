import { createFileRoute, Link, notFound } from '@tanstack/react-router';
import { getApprovalRequestOptions } from '@/api/gen/@tanstack/react-query.gen';
import { RequestDetail } from '@/features/approvals/RequestDetail';
import styles from '@/features/history/shared.module.css';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/approvals/$number')({
  params: {
    parse: (p) => ({ number: p.number }),
    stringify: (p) => ({ number: p.number }),
  },
  loader: ({ context, params }) => {
    const number = Number(params.number);
    if (!Number.isInteger(number) || number < 1) throw notFound();
    return context.queryClient.ensureQueryData(
      getApprovalRequestOptions({ path: { org: params.org, number } }),
    );
  },
  component: Page,
});

function Page() {
  const { org, number } = Route.useParams();
  return (
    <>
      <TopBar
        org={org}
        title={
          <>
            <Link to="/o/$org/approvals" params={{ org }} className={styles.crumb}>
              {tr('审批')}
            </Link>
            <span className={styles.crumbSep} aria-hidden>
              /
            </span>
            <span>#{number}</span>
          </>
        }
      />
      <RequestDetail key={number} org={org} number={Number(number)} />
    </>
  );
}
