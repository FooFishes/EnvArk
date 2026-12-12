import { createFileRoute } from '@tanstack/react-router';
import { CAList } from '@/features/certs/CAList';
import { TopBar } from '@/features/shell/TopBar';

export const Route = createFileRoute('/o/$org/ca/')({
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  return (
    <>
      <TopBar org={org} title="证书" />
      <CAList org={org} />
    </>
  );
}
