import { createFileRoute } from '@tanstack/react-router';
import { listMachineIdentitiesOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { MachineList, type MachineListSearch } from '@/features/members/machines/MachineList';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/o/$org/members/machines/')({
  validateSearch: (search: Record<string, unknown>): MachineListSearch => ({
    q: typeof search.q === 'string' && search.q !== '' ? search.q : undefined,
  }),
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.machine'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(listMachineIdentitiesOptions({ path: { org: params.org } })),
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  return (
    <>
      <TopBar org={org} title={tr('成员与权限')} />
      <MachineList
        org={org}
        search={search}
        onSearchChange={(next) =>
          void navigate({ search: (prev) => ({ q: { ...prev, ...next }.q || undefined }), replace: true })
        }
      />
    </>
  );
}
