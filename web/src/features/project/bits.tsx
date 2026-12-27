import { Link } from '@tanstack/react-router';
import clsx from 'clsx';
import { CornerDownRight } from 'lucide-react';
import type { MouseEvent } from 'react';
import type { Secret } from '@/api/gen/types.gen';
import { tr } from '@/i18n';
import { actorName } from '@/lib/format';
import { layout } from '@/ui';
import styles from './bits.module.css';

/** Masked values always show the same number of dots, whatever the length. */
export const DOTS = '••••••••••••';

export function Dots({ className }: { className?: string }) {
  return (
    <span className={clsx(layout.dots, className)} role="img" aria-label={tr('已隐藏')}>
      {DOTS}
    </span>
  );
}

const typeNames: Record<Secret['value_type'], string> = {
  text: tr('单行'),
  multiline: tr('多行'),
  file: tr('文件'),
};

/** Short value type for the table: 单行, 多行, 文件. */
export function typeName(t: Secret['value_type']): string {
  return typeNames[t];
}

interface RefLinkProps {
  org: string;
  project: string;
  environment: string;
  folder: string;
  keyName: string;
  secretId?: string | null;
  /** The source was deleted: plain muted text, no link. */
  broken?: boolean;
  className?: string;
}

/** A reference to another key: arrow and project/environment/key; opens that key. */
export function RefLink({
  org,
  project,
  environment,
  folder,
  keyName,
  secretId,
  broken,
  className,
}: RefLinkProps) {
  const text = `${project}/${environment}/${keyName}`;
  if (broken || !secretId) {
    return (
      <span className={clsx(styles.ref, styles.broken, className)}>
        <CornerDownRight size={13} strokeWidth={2.2} aria-hidden />
        <span className={styles.refText}>{text}</span>
      </span>
    );
  }
  return (
    <Link
      to="/o/$org/projects/$project/e/$env"
      params={{ org, project, env: environment }}
      search={{ folder: folder || undefined, key: secretId }}
      className={clsx(styles.ref, className)}
      onClick={(e: MouseEvent) => e.stopPropagation()}
    >
      <CornerDownRight size={13} strokeWidth={2.2} aria-hidden />
      <span className={styles.refText}>{text}</span>
    </Link>
  );
}

export type Op = 'create' | 'update' | 'delete';

const ops: Record<Op, [string, string]> = {
  create: ['+', tr('新增')],
  update: ['~', tr('修改')],
  delete: ['−', tr('删除')],
};

/** The kind of a change in a list of changes about to happen. */
export function OpTag({ op }: { op: Op }) {
  const [sym, text] = ops[op];
  return (
    <span className={styles.op}>
      <b aria-hidden>{sym}</b>
      {text}
    </span>
  );
}

/** The time and the user of a change: 3 天前 bob. */
export function Stamp({ time, by }: { time: string; by: string }) {
  return (
    <span className={styles.stamp}>
      {time}
      <span className={layout.by}>{actorName(by)}</span>
    </span>
  );
}
