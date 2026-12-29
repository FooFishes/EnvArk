import type { ParentPage } from '@/features/shell/TopBar';
import { tr } from '@/i18n';

/** The pages above one of a project's further pages: 密钥 / payment-api. */
export const projectParents = (org: string, project: string): ParentPage[] => [
  { label: tr('密钥'), link: { to: '/o/$org/projects', params: { org } } },
  { label: project, link: { to: '/o/$org/projects/$project', params: { org, project } } },
];
