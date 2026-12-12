import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { Lock, Plus } from 'lucide-react';
import type { EnvironmentSummary } from '@/api/gen/types.gen';
import { Button, Count, envClass } from '@/ui';
import buttonStyles from '@/ui/Button.module.css';
import styles from './EnvTabs.module.css';

interface EnvTabsProps {
  org: string;
  project: string;
  environments: EnvironmentSummary[];
  current: string;
  canCreate: boolean;
  canDelete: boolean;
  /** Shows the KMS entry of the project. */
  kms?: boolean;
  onCreate: () => void;
  onDelete: () => void;
}

/** One colored tab per environment; the current one is taller and joins the panel below. */
export function EnvTabs({
  org,
  project,
  environments,
  current,
  canCreate,
  canDelete,
  kms,
  onCreate,
  onDelete,
}: EnvTabsProps) {
  return (
    <div className={styles.bar}>
      <nav className={styles.tabs} aria-label="环境" data-tabs>
        {environments.map((e) => (
          <Link
            key={e.name}
            to="/o/$org/projects/$project/e/$env"
            params={{ org, project, env: e.name }}
            className={clsx(styles.tab, envClass(e.color))}
            aria-current={e.name === current ? 'page' : undefined}
          >
            {e.name}
            <span className={styles.count}>
              <Count value={e.key_count} />
            </span>
            {e.protected && (
              <span className={styles.lock}>
                <Lock size={11} strokeWidth={2.6} aria-hidden />
                受保护
              </span>
            )}
          </Link>
        ))}
        {canCreate && (
          <button type="button" className={clsx(styles.tab, styles.add)} onClick={onCreate}>
            <Plus size={13} strokeWidth={2.4} aria-hidden />
            新建环境
          </button>
        )}
      </nav>
      <div className={styles.actions}>
        <Link
          to="/o/$org/projects/$project/compare"
          params={{ org, project }}
          className={buttonStyles.button}
        >
          对比环境
        </Link>
        <Link
          to="/o/$org/projects/$project/e/$env/history"
          params={{ org, project, env: current }}
          className={buttonStyles.button}
        >
          环境历史
        </Link>
        {kms && (
          <Link to="/o/$org/projects/$project/kms" params={{ org, project }} className={buttonStyles.button}>
            KMS
          </Link>
        )}
        {canDelete && (
          <Button variant="dangerText" onClick={onDelete}>
            删除环境
          </Button>
        )}
      </div>
    </div>
  );
}
