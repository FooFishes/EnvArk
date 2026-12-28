import clsx from 'clsx';
import type { ReactNode } from 'react';
import { tr } from '@/i18n';
import { CapText } from './CapText';
import styles from './Tag.module.css';

export type TagVariant = 'default' | 'outline' | 'ink' | 'quiet' | 'weak' | 'danger';

/** A short status: 受保护, 被 3 个项目引用, 来源已删除. */
export function Tag({
  variant = 'default',
  icon,
  children,
}: {
  variant?: TagVariant;
  icon?: ReactNode;
  children: ReactNode;
}) {
  return (
    <span className={clsx(styles.tag, variant !== 'default' && styles[variant])}>
      {icon}
      <CapText>{children}</CapText>
    </span>
  );
}

export type ChangeMark = 'added' | 'modified' | 'removed';

const marks: Record<ChangeMark, [string, string]> = {
  added: ['+', tr('新增')],
  modified: ['~', tr('已修改')],
  removed: ['−', tr('待删除')],
};

/** Marks an unsaved change after a key name. */
export function ChangeTag({ mark }: { mark: ChangeMark }) {
  const [sym, text] = marks[mark];
  return (
    <span className={clsx(styles.tag, styles.mark)}>
      <b aria-hidden>{sym}</b>
      <CapText>{text}</CapText>
    </span>
  );
}
