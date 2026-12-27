import { createFileRoute, redirect } from '@tanstack/react-router';

/** Where 个人设置 used to be; it belongs to the user, not to an organization. */
export const Route = createFileRoute('/o/$org/profile')({
  beforeLoad: () => {
    throw redirect({ to: '/profile', replace: true });
  },
});
