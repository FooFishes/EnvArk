import { createFileRoute } from '@tanstack/react-router';
import { Profile } from '@/features/profile/Profile';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

export const Route = createFileRoute('/_personal/profile')({
  component: () => (
    <>
      <TopBar title={tr('个人设置')} />
      <Profile />
    </>
  ),
});
