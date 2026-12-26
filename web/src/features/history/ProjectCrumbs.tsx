import { Link } from '@tanstack/react-router';
import type { ReactNode } from 'react';
import { tr } from '@/i18n';
import s from './shared.module.css';

/** The page title after the organization: 密钥 / payment-api / 环境历史. */
export function ProjectCrumbs({ org, project, title }: { org: string; project: string; title: ReactNode }) {
  const sep = (
    <span className={s.crumbSep} aria-hidden>
      /
    </span>
  );
  return (
    <>
      <Link to="/o/$org/projects" params={{ org }} className={s.crumb}>
        {tr('密钥')}
      </Link>
      {sep}
      <Link to="/o/$org/projects/$project" params={{ org, project }} className={s.crumb}>
        {project}
      </Link>
      {sep}
      {title}
    </>
  );
}
