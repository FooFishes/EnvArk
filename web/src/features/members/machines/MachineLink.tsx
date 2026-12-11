import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { morphPath, morphSource } from '@/lib/morph';
import styles from '../Members.module.css';

/** The name of an AppRole or trust rule, linking to its page. */
export function MachineLink({
  org,
  id,
  name,
  kind,
}: {
  org: string;
  id: string;
  name: string;
  kind: 'approle' | 'oidc';
}) {
  const className = clsx(styles.link, styles.name);
  return kind === 'approle' ? (
    <Link
      to="/o/$org/members/machines/approles/$approle"
      params={{ org, approle: id }}
      className={className}
      {...morphSource(morphPath(org, 'members', 'machines', 'approles', id))}
    >
      {name}
    </Link>
  ) : (
    <Link
      to="/o/$org/members/machines/trust-rules/$rule"
      params={{ org, rule: id }}
      className={className}
      {...morphSource(morphPath(org, 'members', 'machines', 'trust-rules', id))}
    >
      {name}
    </Link>
  );
}
