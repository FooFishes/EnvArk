import { type ReactNode, useId } from 'react';
import { layout } from '@/ui';
import styles from './Certs.module.css';

/** A titled part of a CA page, with actions at the end of its title row. */
export function Section({
  title,
  actions,
  children,
}: {
  title: string;
  actions?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section className={styles.section} aria-labelledby={id}>
      <div className={styles.sectionHead}>
        <h2 id={id} className={layout.sectionLabel}>
          {title}
        </h2>
        <span className={layout.spacer} />
        {actions}
      </div>
      {children}
    </section>
  );
}
