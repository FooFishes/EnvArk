import { Eye } from 'lucide-react';
import { tr } from '@/i18n';
import { BlurText } from './BlurText';
import { Button, type ButtonProps } from './Button';
import styles from './RevealButton.module.css';

/** Shown values hide again after this long. */
export const REVEAL_FOR = 30_000;

interface RevealButtonProps extends Omit<ButtonProps, 'icon' | 'children'> {
  shown: boolean;
  /** After 显示 and 隐藏: 值. */
  what?: string;
}

/** 显示 and 隐藏 of a hidden value; while it shows, a ring runs down the time it has left. */
export function RevealButton({ shown, what = '', ...rest }: RevealButtonProps) {
  return (
    <Button
      {...rest}
      icon={
        <span className={styles.icon} data-shown={shown || undefined}>
          <Eye size={14} strokeWidth={2.1} aria-hidden />
          <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" aria-hidden>
            <circle className={styles.track} cx="8" cy="8" r="6.5" strokeWidth="2" />
            {shown && (
              <circle
                className={styles.left}
                style={{ animationDuration: `${REVEAL_FOR}ms` }}
                cx="8"
                cy="8"
                r="6.5"
                pathLength="1"
                strokeWidth="2"
              />
            )}
          </svg>
        </span>
      }
    >
      <BlurText>{`${shown ? tr('隐藏') : tr('显示')}${what}`}</BlurText>
    </Button>
  );
}
