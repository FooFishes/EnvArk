import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { Building2, LogOut } from 'lucide-react';
import { logoutMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { Button, EmptyState } from '@/ui';
import { EntryPage } from './EntryLayout';

/** A logged-in user who belongs to no organization. */
export function NoOrgPage() {
  const navigate = useNavigate();
  const qc = useQueryClient();
  const logout = useMutation({
    ...logoutMutation(),
    onSettled: async () => {
      qc.clear();
      await navigate({ to: '/login' });
    },
  });

  return (
    <EntryPage language>
      <EmptyState
        icon={<Building2 size={22} strokeWidth={1.8} />}
        title={tr('暂无组织')}
        action={
          <Button
            variant="secondary"
            size="lg"
            icon={<LogOut size={15} strokeWidth={2.2} aria-hidden />}
            pending={logout.isPending}
            onClick={() => logout.mutate({})}
          >
            {tr('退出登录')}
          </Button>
        }
      />
    </EntryPage>
  );
}
