import clsx from 'clsx';
import { Check, CircleAlert } from 'lucide-react';
import { type ReactNode, useCallback, useRef, useState } from 'react';
import { LanguageMenu } from '@/features/shell/LanguageMenu';
import { VersionNotice } from '@/features/shell/VersionNotice';
import { tr } from '@/i18n';
import { followHeight, swapInPlace } from '@/lib/motion';
import { layout, Mark, Wordmark } from '@/ui';
import styles from './entry.module.css';

export { styles as entryStyles };

/**
 * A page outside the organization shell: one centered island on the ground.
 * `language` adds the language menu in the top corner, only where loading the page
 * again loses nothing: not in a flow of steps or on an opened share link.
 * `plain` leaves out the brand, for a page that shows it in its own way.
 */
export function EntryPage({
  wide,
  language,
  plain,
  children,
}: {
  wide?: boolean;
  plain?: boolean;
  language?: boolean;
  children: ReactNode;
}) {
  return (
    <div className={styles.page}>
      {language && (
        <div className={styles.language}>
          <LanguageMenu />
        </div>
      )}
      <VersionNotice />
      {/* The card is centered: a step or an error that changes its height would move all of it at once. */}
      <main
        ref={followHeight}
        className={clsx(layout.island, styles.card, wide && styles.wide, plain && styles.plain)}
        data-surface
      >
        {!plain && (
          <div className={styles.brand}>
            <Mark size={26} />
            <Wordmark />
          </div>
        )}
        {children}
      </main>
    </div>
  );
}

/** The cause of a failed form, shown above its fields. */
export function ErrorBanner({ children }: { children: ReactNode }) {
  return (
    <div role="alert" className={styles.banner}>
      <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
      {children}
    </div>
  );
}

/**
 * The step of a flow on an entry card. Going to another step moves the step
 * the way the user goes while the card glides to its new size
 * (entry.module.css), instead of the card jumping or showing empty.
 */
export function useStep(initial = 0) {
  const [step, setStep] = useState(initial);
  const current = useRef(step);
  current.current = step;
  const go = useCallback((next: number) => {
    if (next === current.current) return;
    swapInPlace(() => setStep(next), next > current.current ? 'forward' : 'backward');
  }, []);
  return [step, go] as const;
}

/** Numbered steps of a flow; finished steps show a check. `current` counts from 0. */
export function Stepper({ label, steps, current }: { label: string; steps: string[]; current: number }) {
  return (
    <ol aria-label={label} className={styles.steps}>
      {steps.map((name, i) => {
        const done = i < current;
        const active = i === current;
        return (
          <li
            key={name}
            className={clsx(styles.step, done && styles.stepDone, active && styles.stepCurrent)}
            aria-current={active ? 'step' : undefined}
          >
            <span className={styles.stepMark} aria-hidden>
              {done ? <Check size={13} strokeWidth={2.8} /> : i + 1}
            </span>
            <span className={styles.stepName}>
              {name}
              {done && <span className="sr-only">{tr('（已完成）')}</span>}
            </span>
            {i < steps.length - 1 && <span aria-hidden className={styles.stepLine} />}
          </li>
        );
      })}
    </ol>
  );
}
