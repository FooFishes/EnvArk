import { createFileRoute } from '@tanstack/react-router';
import { ApiError } from '@/api/client';
import { requireMembersItem } from '@/features/members/access';
import { PolicyForm, type PolicyFormInitial } from '@/features/members/PolicyForm';
import { MembersCrumbs } from '@/features/members/ui';
import { permission } from '@/features/session/session';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

const text = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined);

export const Route = createFileRoute('/o/$org/members/policies/new')({
  validateSearch: (search: Record<string, unknown>): PolicyFormInitial => ({
    subject_type:
      search.subject_type === 'user' || search.subject_type === 'group' || search.subject_type === 'machine'
        ? search.subject_type
        : undefined,
    subject: text(search.subject),
    project: text(search.project),
  }),
  beforeLoad: async ({ context, params }) => {
    const access = await requireMembersItem(context.queryClient, params.org, 'members.policies');
    if (permission(access, 'members.policies') !== 'edit') throw new ApiError(403, 'forbidden', '');
  },
  component: Page,
});

function Page() {
  const { org } = Route.useParams();
  const search = Route.useSearch();
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('路径策略'), to: '/o/$org/members/policies' }}
            title={tr('新建路径策略')}
          />
        }
      />
      <PolicyForm org={org} initial={search} />
    </>
  );
}
