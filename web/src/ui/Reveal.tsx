import clsx from 'clsx';
import { type CSSProperties, type ReactNode, useEffect, useRef, useState } from 'react';
import styles from './Reveal.module.css';

interface RevealProps {
  /** Whether the content is there; changes open or close it by height. */
  show: boolean;
  children: ReactNode;
  className?: string;
  /** After the content has closed and left the page. */
  onClosed?: () => void;
  /**
   * The gap the parent leaves between its items, in px; the gap opens and
   * closes with the content instead of jumping when the content leaves.
   */
  gap?: number;
  /** Anchors the content to the bottom, as for a bar that rises into place. */
  fromBottom?: boolean;
  /**
   * Opens by width instead, for a panel beside the page: the panel slides in
   * from the right while the page beside it narrows.
   */
  sideways?: boolean;
}

/**
 * Content that comes and goes while the page stays: a notice, an error under a
 * field, the bar of unsaved changes. Opening and closing animate its height,
 * so the page around it moves instead of jumping. Content that is already
 * there when the page is drawn is shown at once, so opening a page does not
 * replay it; while closing, the content keeps its last look.
 */
export function Reveal({ show, children, className, onClosed, gap, fromBottom, sideways }: RevealProps) {
  const [mounted, setMounted] = useState(show);
  const [settled, setSettled] = useState(show);
  // Present from the first draw: no entrance.
  const instant = useRef(show);
  const lastChildren = useRef(children);
  if (show) lastChildren.current = children;
  if (show && !mounted) {
    setMounted(true);
    setSettled(false);
  }
  if (!show && settled) setSettled(false);

  const done = () => {
    if (show) {
      setSettled(true);
      return;
    }
    instant.current = false;
    setMounted(false);
    onClosed?.();
  };
  const doneRef = useRef(done);
  doneRef.current = done;

  // A fallback for when no transition runs (the element hidden, motion off).
  useEffect(() => {
    if (!mounted || (show && settled)) return;
    const t = setTimeout(() => doneRef.current(), 900);
    return () => clearTimeout(t);
  }, [show, mounted, settled]);

  if (!mounted) return null;
  return (
    <div
      className={clsx(styles.reveal, fromBottom && styles.bottom, sideways && styles.sideways, className)}
      style={gap ? ({ '--reveal-gap': `${gap}px` } as CSSProperties) : undefined}
      data-reveal=""
      data-closing={show ? undefined : ''}
      data-instant={instant.current ? '' : undefined}
      data-settled={settled ? '' : undefined}
      // Leaving content is already gone for keyboards and screen readers.
      aria-hidden={show ? undefined : true}
      inert={!show}
      onTransitionEnd={(e) => {
        if (e.target !== e.currentTarget) return;
        if (e.propertyName === (sideways ? 'grid-template-columns' : 'grid-template-rows')) done();
      }}
    >
      <div className={styles.inner}>
        <div className={styles.content}>{show ? children : lastChildren.current}</div>
      </div>
    </div>
  );
}
