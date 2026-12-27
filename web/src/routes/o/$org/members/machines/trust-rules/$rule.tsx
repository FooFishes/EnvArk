import { useQuery } from '@tanstack/react-query';
import { createFileRoute } from '@tanstack/react-router';
import { getTrustRuleOptions } from '@/api/gen/@tanstack/react-query.gen';
import { requireMembersItem } from '@/features/members/access';
import { TrustRuleDetail } from '@/features/members/machines/MachineDetail';
import { MembersCrumbs } from '@/features/members/ui';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';
import { morphPath } from '@/lib/morph';

export const Route = createFileRoute('/o/$org/members/machines/trust-rules/$rule')({
  beforeLoad: ({ context, params }) => requireMembersItem(context.queryClient, params.org, 'members.machine'),
  loader: ({ context, params }) =>
    context.queryClient.ensureQueryData(
      getTrustRuleOptions({ path: { org: params.org, rule: params.rule } }),
    ),
  component: Page,
});

function Page() {
  const { org, rule } = Route.useParams();
  const { data } = useQuery(getTrustRuleOptions({ path: { org, rule } }));
  return (
    <>
      <TopBar
        org={org}
        title={
          <MembersCrumbs
            org={org}
            tab={{ label: tr('机器身份'), to: '/o/$org/members/machines' }}
            title={data?.trust_rule.name ?? ''}
            morph={morphPath(org, 'members', 'machines', 'trust-rules', rule)}
          />
        }
      />
      <TrustRuleDetail key={rule} org={org} id={rule} />
    </>
  );
}
