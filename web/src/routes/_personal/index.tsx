import { createFileRoute } from '@tanstack/react-router';
import { HomePage } from '@/features/home/HomePage';
import { TopBar } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

/** The first page after login: the user's organizations. */
export const Route = createFileRoute('/_personal/')({
  component: () => (
    <>
      <TopBar title={tr('总览')} />
      <HomePage />
    </>
  ),
});
